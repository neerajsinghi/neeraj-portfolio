// Package comments finds reader comments on published DEV articles and
// LinkedIn posts that the author has not answered, drafts replies to them,
// and posts the approved LinkedIn replies.
//
// DEV's API reads comments but cannot write them, so approved DEV replies are
// posted by scripts/devto-reply.mjs through a signed-in browser. LinkedIn's
// API writes comments with w_member_social but reads them only with
// r_member_social, which LinkedIn grants to few apps; without it LinkedIn
// comments cannot be seen and ErrLinkedInRead is returned.
package comments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	PlatformDEV      = "devto"
	PlatformLinkedIn = "linkedin"
)

// Reply is one reader comment and the reply drafted for it. An empty Reply
// means "do not answer"; the entry stays in the file so the comment is not
// drafted again.
type Reply struct {
	Platform   string `json:"platform"`
	PostID     string `json:"post_id"`
	PostTitle  string `json:"post_title,omitempty"`
	PostURL    string `json:"post_url,omitempty"`
	CommentID  string `json:"comment_id"`
	CommentURL string `json:"comment_url,omitempty"`
	// ParentID is LinkedIn-only: the top-level comment the reply nests under.
	ParentID string `json:"parent_id,omitempty"`
	// Object is LinkedIn-only: the activity URN the thread belongs to.
	Object  string `json:"object,omitempty"`
	Author  string `json:"author,omitempty"`
	Comment string `json:"comment"`
	Reply   string `json:"reply"`
	// Note says why no reply was drafted.
	Note string `json:"note,omitempty"`
	// Context is the post text the drafter sees; it is not written to the file.
	Context string `json:"-"`
	// Thread is the conversation above the comment, oldest first, for the
	// drafter; it is not written to the file.
	Thread []Earlier `json:"-"`
}

// Earlier is one comment above the comment being answered.
type Earlier struct {
	// Author is empty when the platform does not name the commenter.
	Author string
	Text   string
	// Mine marks the post author's own comment.
	Mine bool
}

// File is a batch of drafted replies, reviewed as a pull request.
type File struct {
	CreatedAt string  `json:"created_at"`
	Replies   []Reply `json:"replies"`
}

// Post is a published LinkedIn post whose comments are checked.
type Post struct {
	URN   string
	URL   string
	Title string
	Text  string
}

// ErrLinkedInRead means the token may not read comments (no r_member_social).
var ErrLinkedInRead = errors.New("LinkedIn token cannot read comments")

type Client struct {
	HTTP         *http.Client
	DEVBase      string
	LinkedInBase string
	// DEVPause is the gap between comment reads; DEVBackoff is the base wait
	// after a 429 that names no Retry-After.
	DEVPause   time.Duration
	DEVBackoff time.Duration
}

func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		HTTP: httpClient, DEVBase: "https://dev.to/api", LinkedInBase: "https://api.linkedin.com/rest",
		DEVPause: time.Second, DEVBackoff: 5 * time.Second,
	}
}

// ── DEV ─────────────────────────────────────────────────────────────────────

type devArticle struct {
	ID            int       `json:"id"`
	Title         string    `json:"title"`
	Description   string    `json:"description"`
	URL           string    `json:"url"`
	CommentsCount int       `json:"comments_count"`
	PublishedAt   time.Time `json:"published_at"`
}

type devComment struct {
	IDCode   string `json:"id_code"`
	BodyHTML string `json:"body_html"`
	User     struct {
		Username string `json:"username"`
		Name     string `json:"name"`
	} `json:"user"`
	Children []devComment `json:"children"`
}

// DEV allows only a few unauthenticated reads a second and answers the rest
// with 429, so reads are spaced out and a 429 is retried after the wait DEV
// asks for.
const devAttempts = 5

func (c *Client) devGet(ctx context.Context, path, apiKey string, output any) error {
	for attempt := 1; ; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.DEVBase+path, nil)
		if err != nil {
			return err
		}
		if apiKey != "" {
			request.Header.Set("api-key", apiKey)
		}
		request.Header.Set("Accept", "application/vnd.forem.api-v1+json")
		// DEV rejects Go's default user agent.
		request.Header.Set("User-Agent", "neeraj-portfolio-content/1.0")
		response, err := c.HTTP.Do(request)
		if err != nil {
			return err
		}
		if response.StatusCode == http.StatusTooManyRequests && attempt < devAttempts {
			wait := time.Duration(attempt) * c.DEVBackoff
			if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 && seconds <= 120 {
				wait = time.Duration(seconds) * time.Second
			}
			response.Body.Close()
			if err := sleep(ctx, wait); err != nil {
				return err
			}
			continue
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
			return fmt.Errorf("HTTP %d: %s", response.StatusCode, truncate(string(raw), 300))
		}
		return json.NewDecoder(response.Body).Decode(output)
	}
}

func sleep(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// PendingDEV returns comments on the author's articles published within the
// window that are addressed to the author and that the author has not replied
// to. A comment counts as answered once one of its direct replies is the
// author's. A reader's reply to another reader is their conversation and is
// left alone, unless it mentions the author.
func (c *Client) PendingDEV(ctx context.Context, apiKey string, since time.Time) ([]Reply, error) {
	if apiKey == "" {
		return nil, errors.New("DEVTO_API_KEY is required")
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := c.devGet(ctx, "/users/me", apiKey, &me); err != nil {
		return nil, fmt.Errorf("read DEV user: %w", err)
	}
	if me.Username == "" {
		return nil, errors.New("DEV did not return a username for this API key")
	}
	var articles []devArticle
	if err := c.devGet(ctx, "/articles/me/published?per_page=100", apiKey, &articles); err != nil {
		return nil, fmt.Errorf("list DEV articles: %w", err)
	}
	var pending []Reply
	for _, article := range articles {
		if article.CommentsCount == 0 || article.PublishedAt.Before(since) {
			continue
		}
		if err := sleep(ctx, c.DEVPause); err != nil {
			return nil, err
		}
		var tree []devComment
		if err := c.devGet(ctx, fmt.Sprintf("/comments?a_id=%d", article.ID), apiKey, &tree); err != nil {
			return nil, fmt.Errorf("read comments on %s: %w", article.URL, err)
		}
		postText := article.Title
		if article.Description != "" {
			postText += "\n\n" + article.Description
		}
		collectDEV(tree, nil, me.Username, func(comment devComment, above []devComment) {
			var thread []Earlier
			for _, earlier := range above {
				// Deleted and hidden comments have nothing to show.
				if text := strings.TrimSpace(PlainText(earlier.BodyHTML)); text != "" {
					thread = append(thread, Earlier{
						Author: firstNonEmpty(earlier.User.Name, earlier.User.Username), Text: text,
						Mine: strings.EqualFold(earlier.User.Username, me.Username),
					})
				}
			}
			pending = append(pending, Reply{
				Platform: PlatformDEV, PostID: fmt.Sprint(article.ID), PostTitle: article.Title, PostURL: article.URL,
				CommentID:  comment.IDCode,
				CommentURL: "https://dev.to/" + comment.User.Username + "/comment/" + comment.IDCode,
				Author:     firstNonEmpty(comment.User.Name, comment.User.Username),
				Comment:    PlainText(comment.BodyHTML), Context: postText, Thread: thread,
			})
		})
	}
	return pending, nil
}

// collectDEV walks a comment tree. above is the chain of comments the tree's
// comments sit under, outermost first; the last one is the comment they reply
// to. At the top level they reply to the article, and under a deleted comment
// nobody can say whom they reply to. add gets each pending comment with its
// chain, which it must not keep past the call.
func collectDEV(tree []devComment, above []devComment, me string, add func(comment devComment, above []devComment)) {
	parent := ""
	if len(above) > 0 {
		parent = above[len(above)-1].User.Username
	}
	for _, comment := range tree {
		text := strings.TrimSpace(PlainText(comment.BodyHTML))
		toAuthor := parent == "" || strings.EqualFold(parent, me) || mentions(text, me)
		// Deleted and hidden comments come back without an author or body.
		if toAuthor && comment.User.Username != "" && !strings.EqualFold(comment.User.Username, me) && text != "" {
			answered := false
			for _, child := range comment.Children {
				if strings.EqualFold(child.User.Username, me) {
					answered = true
					break
				}
			}
			if !answered {
				add(comment, above)
			}
		}
		collectDEV(comment.Children, append(above[:len(above):len(above)], comment), me, add)
	}
}

// mentions reports whether text contains @username as a whole handle.
func mentions(text, username string) bool {
	text, handle := strings.ToLower(text), "@"+strings.ToLower(username)
	for start := 0; ; {
		at := strings.Index(text[start:], handle)
		if at < 0 {
			return false
		}
		end := start + at + len(handle)
		if end == len(text) || !isHandleChar(text[end]) {
			return true
		}
		start = end
	}
}

func isHandleChar(char byte) bool {
	return char == '_' || char >= '0' && char <= '9' || char >= 'a' && char <= 'z'
}

var (
	blockBreak = regexp.MustCompile(`(?i)</(p|div|li|pre|h[1-6]|blockquote)>|<br\s*/?>`)
	anyTag     = regexp.MustCompile(`<[^>]+>`)
	blankRun   = regexp.MustCompile(`\n{3,}`)
)

// PlainText turns DEV's comment HTML into text.
func PlainText(body string) string {
	text := blockBreak.ReplaceAllString(body, "\n")
	text = html.UnescapeString(anyTag.ReplaceAllString(text, ""))
	return strings.TrimSpace(blankRun.ReplaceAllString(text, "\n\n"))
}

// ── LinkedIn ────────────────────────────────────────────────────────────────

type LinkedInAuth struct {
	Token     string
	AuthorURN string
	Version   string
}

func (auth LinkedInAuth) valid() error {
	if auth.Token == "" || auth.AuthorURN == "" || auth.Version == "" {
		return errors.New("LINKEDIN_ACCESS_TOKEN, LINKEDIN_AUTHOR_URN, and LINKEDIN_VERSION are required")
	}
	return nil
}

type linkedInComment struct {
	Actor      string `json:"actor"`
	CommentURN string `json:"commentUrn"`
	Object     string `json:"object"`
	Message    struct {
		Text string `json:"text"`
	} `json:"message"`
	Created struct {
		Time int64 `json:"time"`
	} `json:"created"`
	CommentsSummary struct {
		Total int `json:"aggregatedTotalComments"`
	} `json:"commentsSummary"`
}

func (c *Client) linkedInRequest(ctx context.Context, method, target string, auth LinkedInAuth, body any) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.LinkedInBase+"/socialActions/"+url.QueryEscape(target)+"/comments", reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+auth.Token)
	request.Header.Set("Linkedin-Version", auth.Version)
	request.Header.Set("X-Restli-Protocol-Version", "2.0.0")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return request, nil
}

func (c *Client) linkedInComments(ctx context.Context, target string, auth LinkedInAuth) ([]linkedInComment, error) {
	request, err := c.linkedInRequest(ctx, http.MethodGet, target, auth, nil)
	if err != nil {
		return nil, err
	}
	request.URL.RawQuery = "count=100"
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: HTTP %d: %s", ErrLinkedInRead, response.StatusCode, truncate(string(raw), 300))
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", response.StatusCode, truncate(string(raw), 300))
	}
	var page struct {
		Elements []linkedInComment `json:"elements"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, err
	}
	sort.SliceStable(page.Elements, func(i, j int) bool { return page.Elements[i].Created.Time < page.Elements[j].Created.Time })
	return page.Elements, nil
}

// PendingLinkedIn returns the comment threads on the given posts that are
// waiting for the author. LinkedIn threads are two levels deep and do not say
// which comment a reply answers, so:
//   - a thread the author has not joined is answered at its top-level
//     comment; the replies under it are readers talking to that reader;
//   - a thread the author has joined is pending when its newest comment is
//     not the author's, and that newest comment is the one answered.
//
// The reply always nests under the top-level comment.
func (c *Client) PendingLinkedIn(ctx context.Context, auth LinkedInAuth, posts []Post) ([]Reply, error) {
	if err := auth.valid(); err != nil {
		return nil, err
	}
	var pending []Reply
	for _, post := range posts {
		threads, err := c.linkedInComments(ctx, post.URN, auth)
		if err != nil {
			return pending, fmt.Errorf("read comments on %s: %w", post.URN, err)
		}
		for _, top := range threads {
			last := top
			var thread []Earlier
			if top.CommentsSummary.Total > 0 {
				children, err := c.linkedInComments(ctx, top.CommentURN, auth)
				if err != nil {
					return pending, fmt.Errorf("read replies to %s: %w", top.CommentURN, err)
				}
				joined := false
				for _, child := range children {
					joined = joined || child.Actor == auth.AuthorURN
				}
				if joined {
					last = children[len(children)-1]
					// LinkedIn gives commenters as URNs, not names.
					for _, earlier := range append([]linkedInComment{top}, children[:len(children)-1]...) {
						if text := strings.TrimSpace(earlier.Message.Text); text != "" {
							thread = append(thread, Earlier{Text: text, Mine: earlier.Actor == auth.AuthorURN})
						}
					}
				}
			}
			if last.Actor == auth.AuthorURN || strings.TrimSpace(last.Message.Text) == "" {
				continue
			}
			pending = append(pending, Reply{
				Platform: PlatformLinkedIn, PostID: post.URN, PostTitle: post.Title, PostURL: post.URL,
				CommentID: last.CommentURN, ParentID: top.CommentURN, Object: firstNonEmpty(top.Object, last.Object),
				Comment: strings.TrimSpace(last.Message.Text), Context: post.Text, Thread: thread,
			})
		}
	}
	return pending, nil
}

// Outcome is what PostLinkedIn did with a reply.
type Outcome string

const (
	// Posted: the reply was created.
	Posted Outcome = "posted"
	// AlreadyAnswered: the author has the last word in the thread, so nothing
	// was posted. This is what makes a re-run safe.
	AlreadyAnswered Outcome = "already_answered"
	// Superseded: the thread moved on after the reply was drafted, so nothing
	// was posted. A LinkedIn reply cannot point at a comment; it lands at the
	// end of the thread and reads as an answer to whatever is newest there.
	Superseded Outcome = "superseded"
)

// PostLinkedIn posts one approved reply. It first re-reads the thread, and
// posts only when the reply would still land directly after the comment it
// was written for.
func (c *Client) PostLinkedIn(ctx context.Context, auth LinkedInAuth, reply Reply) (Outcome, error) {
	if err := auth.valid(); err != nil {
		return "", err
	}
	if reply.ParentID == "" || reply.PostID == "" || reply.Object == "" {
		return "", errors.New("linkedin reply needs post_id, parent_id, and object")
	}
	children, err := c.linkedInComments(ctx, reply.ParentID, auth)
	if err != nil {
		return "", err
	}
	if outcome := threadState(children, auth.AuthorURN, reply); outcome != Posted {
		return outcome, nil
	}
	request, err := c.linkedInRequest(ctx, http.MethodPost, reply.PostID, auth, map[string]any{
		"actor": auth.AuthorURN, "object": reply.Object, "parentComment": reply.ParentID,
		"message": map[string]any{"text": reply.Reply},
	})
	if err != nil {
		return "", err
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return "", fmt.Errorf("HTTP %d: %s", response.StatusCode, truncate(string(raw), 300))
	}
	return Posted, nil
}

// threadState decides whether a reply may still be posted, given the replies
// now under its top-level comment, oldest first. It returns Posted when it
// may.
func threadState(children []linkedInComment, author string, reply Reply) Outcome {
	toTop := reply.CommentID == "" || reply.CommentID == reply.ParentID
	if len(children) == 0 {
		// Nothing under the top-level comment. A reply written for a nested
		// comment has lost its target.
		if !toTop {
			return Superseded
		}
		return Posted
	}
	last := children[len(children)-1]
	if last.Actor == author {
		return AlreadyAnswered
	}
	if toTop {
		// Written for the top-level comment of a thread the author had not
		// joined. Other readers' replies under it do not change who it
		// answers; the author's own would, and then the newest comment is the
		// one to answer.
		for _, child := range children {
			if child.Actor == author {
				return Superseded
			}
		}
		return Posted
	}
	// Written for a nested comment: it must still be the newest one.
	if last.CommentURN != reply.CommentID {
		return Superseded
	}
	return Posted
}

// ── reply files ─────────────────────────────────────────────────────────────

func ReadFile(path string) (File, error) {
	var file File
	raw, err := os.ReadFile(path)
	if err != nil {
		return file, err
	}
	return file, json.Unmarshal(raw, &file)
}

// Known returns the comments already drafted in any reply file in the given
// directories, keyed as Key does, so a comment that is waiting for review,
// was answered, or was declined is not drafted twice. A directory that does
// not exist contributes nothing.
func Known(dirs ...string) (map[string]bool, error) {
	known := map[string]bool{}
	for _, dir := range dirs {
		paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			file, err := ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			for _, reply := range file.Replies {
				known[Key(reply)] = true
			}
		}
	}
	return known, nil
}

func Key(reply Reply) string { return reply.Platform + "|" + reply.CommentID }

func (c *Client) do(request *http.Request, output any) error {
	response, err := c.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("HTTP %d: %s", response.StatusCode, truncate(string(raw), 300))
	}
	return json.NewDecoder(response.Body).Decode(output)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func truncate(text string, limit int) string {
	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}
