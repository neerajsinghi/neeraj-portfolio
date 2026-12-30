package blog

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var (
	ErrNotFound  = errors.New("blog post not found")
	ErrConflict  = errors.New("blog post was changed by another request")
	ErrForbidden = errors.New("operation is not permitted for this role")
)

type Store interface {
	ListPublished(context.Context, int) ([]Post, error)
	GetPublishedBySlug(context.Context, string) (Post, error)
	ListAll(context.Context, int) ([]Post, error)
	Create(context.Context, WriteInput, Principal) (Post, error)
	Update(context.Context, string, WriteInput, Principal) (Post, error)
	Delete(context.Context, string, Principal) error
	PublishDue(context.Context) ([]Post, error)
	PendingExternalPublish(context.Context) ([]Post, error)
	RecordExternalPublish(ctx context.Context, id, platform, url string) error
}

type MongoStore struct {
	client    *mongo.Client
	posts     *mongo.Collection
	revisions *mongo.Collection
	audit     *mongo.Collection
}

type postDocument struct {
	MongoID primitive.ObjectID `bson:"_id,omitempty"`
	Post    `bson:",inline"`
}

type revisionDocument struct {
	PostID    primitive.ObjectID `bson:"post_id"`
	Version   int                `bson:"version"`
	Snapshot  Post               `bson:"snapshot"`
	ChangedBy Author             `bson:"changed_by"`
	CreatedAt time.Time          `bson:"created_at"`
}

type auditDocument struct {
	PostID    primitive.ObjectID `bson:"post_id"`
	Action    string             `bson:"action"`
	Actor     Author             `bson:"actor"`
	CreatedAt time.Time          `bson:"created_at"`
}

func NewMongoStore(ctx context.Context, uri, database string) (*MongoStore, error) {
	if uri == "" {
		return nil, errors.New("MONGODB_URI is required")
	}
	if database == "" {
		database = "neeraj_portfolio"
	}
	clientOptions := options.Client().ApplyURI(uri).
		SetMaxPoolSize(5).
		SetMinPoolSize(0).
		SetMaxConnIdleTime(30 * time.Second).
		SetConnectTimeout(5 * time.Second).
		SetServerSelectionTimeout(5 * time.Second).
		SetSocketTimeout(15 * time.Second)
	client, err := mongo.Connect(ctx, clientOptions)
	if err != nil {
		return nil, fmt.Errorf("connect to MongoDB: %w", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("ping MongoDB: %w", err)
	}

	db := client.Database(database)
	store := &MongoStore{
		client: client, posts: db.Collection("blog_posts"),
		revisions: db.Collection("blog_revisions"), audit: db.Collection("blog_audit"),
	}
	if err := store.ensureIndexes(ctx); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, err
	}
	return store, nil
}

func (store *MongoStore) ensureIndexes(ctx context.Context) error {
	_, err := store.posts.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "slug", Value: 1}}, Options: options.Index().SetUnique(true).SetName("unique_slug")},
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "published_at", Value: -1}}, Options: options.Index().SetName("published_feed")},
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "scheduled_at", Value: 1}}, Options: options.Index().SetName("scheduled_release")},
	})
	if err != nil {
		return fmt.Errorf("create blog indexes: %w", err)
	}
	_, err = store.revisions.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "post_id", Value: 1}, {Key: "version", Value: -1}},
		Options: options.Index().SetUnique(true).SetName("post_version"),
	})
	if err != nil {
		return fmt.Errorf("create revision index: %w", err)
	}
	return nil
}

func (store *MongoStore) ListPublished(ctx context.Context, limit int) ([]Post, error) {
	return store.list(ctx, publicFilter(time.Now().UTC()), limit, bson.D{{Key: "published_at", Value: -1}})
}

func (store *MongoStore) ListAll(ctx context.Context, limit int) ([]Post, error) {
	return store.list(ctx, bson.M{}, limit, bson.D{{Key: "updated_at", Value: -1}})
}

func (store *MongoStore) list(ctx context.Context, filter any, limit int, sort any) ([]Post, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	cursor, err := store.posts.Find(ctx, filter, options.Find().SetLimit(int64(limit)).SetSort(sort))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	posts := make([]Post, 0)
	for cursor.Next(ctx) {
		var document postDocument
		if err := cursor.Decode(&document); err != nil {
			return nil, err
		}
		document.Post.ID = document.MongoID.Hex()
		posts = append(posts, document.Post)
	}
	return posts, cursor.Err()
}

func (store *MongoStore) GetPublishedBySlug(ctx context.Context, slug string) (Post, error) {
	var document postDocument
	filter := publicFilter(time.Now().UTC())
	filter["slug"] = slug
	err := store.posts.FindOne(ctx, filter).Decode(&document)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return Post{}, ErrNotFound
	}
	if err != nil {
		return Post{}, err
	}
	document.Post.ID = document.MongoID.Hex()
	return document.Post, nil
}

func (store *MongoStore) Create(ctx context.Context, input WriteInput, principal Principal) (Post, error) {
	if !principal.CanEdit() || (input.Status != "" && input.Status != StatusDraft && !principal.CanPublish()) {
		return Post{}, ErrForbidden
	}
	if err := input.NormalizeAndValidate(); err != nil {
		return Post{}, err
	}
	now := time.Now().UTC()
	post := Post{
		Slug: input.Slug, Title: input.Title, Description: input.Description,
		ContentMarkdown: input.ContentMarkdown, LinkedInPost: input.LinkedInPost,
		SocialPost: input.SocialPost, Tags: input.Tags, Status: input.Status,
		PublishToDevTo: input.PublishToDevTo, PublishToLinkedIn: input.PublishToLinkedIn,
		AIDisclosure: input.AIDisclosure,
		Author:       Author{Subject: principal.Subject, Email: principal.Email},
		CreatedAt:    now, UpdatedAt: now, SchemaVersion: 1, Version: 1,
	}
	if post.Status == StatusPublished {
		post.PublishedAt = &now
	} else if post.Status == StatusScheduled {
		post.ScheduledAt = input.ScheduledAt
		post.PublishedAt = input.ScheduledAt
	}
	result, err := store.posts.InsertOne(ctx, post)
	if mongo.IsDuplicateKeyError(err) {
		return Post{}, ErrConflict
	}
	if err != nil {
		return Post{}, err
	}
	post.ID = result.InsertedID.(primitive.ObjectID).Hex()
	_ = store.writeAudit(ctx, result.InsertedID.(primitive.ObjectID), "create", principal)
	return post, nil
}

func (store *MongoStore) Update(ctx context.Context, id string, input WriteInput, principal Principal) (Post, error) {
	if !principal.CanEdit() {
		return Post{}, ErrForbidden
	}
	if err := input.NormalizeAndValidate(); err != nil {
		return Post{}, err
	}
	if input.Version < 1 {
		return Post{}, errors.Join(ErrInvalid, errors.New("version is required when updating a post"))
	}
	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return Post{}, ErrNotFound
	}
	var existing postDocument
	if err := store.posts.FindOne(ctx, bson.M{"_id": objectID}).Decode(&existing); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return Post{}, ErrNotFound
		}
		return Post{}, err
	}
	if existing.Version != input.Version {
		return Post{}, ErrConflict
	}
	if !principal.CanPublish() && (existing.Status != StatusDraft || input.Status != StatusDraft) {
		return Post{}, ErrForbidden
	}

	now := time.Now().UTC()
	updated := existing.Post
	updated.Slug, updated.Title, updated.Description = input.Slug, input.Title, input.Description
	updated.ContentMarkdown, updated.LinkedInPost, updated.SocialPost = input.ContentMarkdown, input.LinkedInPost, input.SocialPost
	updated.Tags, updated.Status = input.Tags, input.Status
	updated.PublishToDevTo, updated.PublishToLinkedIn = input.PublishToDevTo, input.PublishToLinkedIn
	// An update that says nothing about AI use keeps what the post already
	// states, so a client that does not know the field cannot erase it.
	if input.AIDisclosure != "" {
		updated.AIDisclosure = input.AIDisclosure
	}
	updated.UpdatedAt, updated.Version = now, existing.Version+1
	updated.ScheduledAt = nil
	if input.Status == StatusPublished {
		if existing.Status != StatusPublished || updated.PublishedAt == nil {
			updated.PublishedAt = &now
		}
	} else if input.Status == StatusScheduled {
		updated.ScheduledAt = input.ScheduledAt
		updated.PublishedAt = input.ScheduledAt
	} else {
		updated.PublishedAt = nil
	}
	result, err := store.posts.ReplaceOne(ctx, bson.M{"_id": objectID, "version": input.Version}, updated)
	if mongo.IsDuplicateKeyError(err) {
		return Post{}, ErrConflict
	}
	if err != nil {
		return Post{}, err
	}
	if result.MatchedCount == 0 {
		return Post{}, ErrConflict
	}
	_, _ = store.revisions.InsertOne(ctx, revisionDocument{
		PostID: objectID, Version: existing.Version, Snapshot: existing.Post,
		ChangedBy: Author{Subject: principal.Subject, Email: principal.Email}, CreatedAt: now,
	})
	_ = store.writeAudit(ctx, objectID, "update", principal)
	updated.ID = id
	return updated, nil
}

func publicFilter(now time.Time) bson.M {
	return bson.M{"$or": bson.A{
		bson.M{"status": StatusPublished},
		bson.M{"status": StatusScheduled, "scheduled_at": bson.M{"$lte": now}},
	}}
}

// PublishDue transitions every scheduled post whose scheduled_at has passed
// to published through the same version/revision/audit path as a normal
// edit, instead of a direct status write. A per-document version check keeps
// this safe against a concurrent admin edit of the same post.
func (store *MongoStore) PublishDue(ctx context.Context) ([]Post, error) {
	now := time.Now().UTC()
	cursor, err := store.posts.Find(ctx, bson.M{"status": StatusScheduled, "scheduled_at": bson.M{"$lte": now}})
	if err != nil {
		return nil, err
	}
	var due []postDocument
	err = cursor.All(ctx, &due)
	cursor.Close(ctx)
	if err != nil {
		return nil, err
	}

	actor := Author{Subject: "scheduled-publish", Email: "scheduled-publish@neerajsinghi.com"}
	published := make([]Post, 0, len(due))
	for _, document := range due {
		result, err := store.posts.UpdateOne(ctx,
			bson.M{"_id": document.MongoID, "version": document.Version},
			bson.M{"$set": bson.M{"status": StatusPublished, "updated_at": now}, "$inc": bson.M{"version": 1}},
		)
		if err != nil || result.MatchedCount == 0 {
			continue // changed concurrently since the read; a later run will retry it
		}
		_, _ = store.revisions.InsertOne(ctx, revisionDocument{
			PostID: document.MongoID, Version: document.Version, Snapshot: document.Post,
			ChangedBy: actor, CreatedAt: now,
		})
		_ = store.writeAudit(ctx, document.MongoID, "publish", Principal{Subject: actor.Subject, Email: actor.Email})

		updated := document.Post
		updated.ID = document.MongoID.Hex()
		updated.Status, updated.UpdatedAt, updated.Version = StatusPublished, now, document.Version+1
		published = append(published, updated)
	}
	return published, nil
}

// PendingExternalPublish returns published posts that still owe an external
// destination — either the initial due-transition's external call failed, or
// the operator enabled a destination after the post was already published.
func (store *MongoStore) PendingExternalPublish(ctx context.Context) ([]Post, error) {
	filter := bson.M{
		"status": StatusPublished,
		"$or": bson.A{
			bson.M{"publish_devto": true, "devto_published_at": bson.M{"$exists": false}},
			bson.M{"publish_linkedin": true, "linkedin_published_at": bson.M{"$exists": false}},
		},
	}
	return store.list(ctx, filter, 100, bson.D{{Key: "updated_at", Value: -1}})
}

// RecordExternalPublish marks a post as published to the given platform so
// PendingExternalPublish and the scheduled-publish handler never retry it.
func (store *MongoStore) RecordExternalPublish(ctx context.Context, id, platform, url string) error {
	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}
	var urlField, timeField string
	switch platform {
	case "devto":
		urlField, timeField = "devto_url", "devto_published_at"
	case "linkedin":
		urlField, timeField = "linkedin_url", "linkedin_published_at"
	default:
		return fmt.Errorf("unsupported platform %q", platform)
	}
	now := time.Now().UTC()
	result, err := store.posts.UpdateOne(ctx,
		bson.M{"_id": objectID},
		bson.M{"$set": bson.M{urlField: url, timeField: now, "updated_at": now}, "$inc": bson.M{"version": 1}},
	)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrNotFound
	}
	return store.writeAudit(ctx, objectID, "publish_"+platform, Principal{Subject: "scheduled-publish", Email: "scheduled-publish@neerajsinghi.com"})
}

func (store *MongoStore) Delete(ctx context.Context, id string, principal Principal) error {
	if !principal.CanDelete() {
		return ErrForbidden
	}
	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}
	result, err := store.posts.DeleteOne(ctx, bson.M{"_id": objectID})
	if err != nil {
		return err
	}
	if result.DeletedCount == 0 {
		return ErrNotFound
	}
	_ = store.writeAudit(ctx, objectID, "delete", principal)
	return nil
}

func (store *MongoStore) writeAudit(ctx context.Context, postID primitive.ObjectID, action string, principal Principal) error {
	_, err := store.audit.InsertOne(ctx, auditDocument{
		PostID: postID, Action: action,
		Actor: Author{Subject: principal.Subject, Email: principal.Email}, CreatedAt: time.Now().UTC(),
	})
	return err
}
