package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"neeraj-portfolio/backend/internal/comments"
	llmanthropic "neeraj-portfolio/backend/internal/llm/anthropic"
	"neeraj-portfolio/backend/internal/publisher"
)

func commentsCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: content comments <draft|post> [options]")
	}
	switch args[0] {
	case "draft":
		return draftReplies(ctx, args[1:])
	case "post":
		return postReplies(ctx, args[1:])
	default:
		return fmt.Errorf("unknown comments command %q", args[0])
	}
}

func linkedInAuth() comments.LinkedInAuth {
	return comments.LinkedInAuth{
		Token: os.Getenv("LINKEDIN_ACCESS_TOKEN"), AuthorURN: os.Getenv("LINKEDIN_AUTHOR_URN"), Version: os.Getenv("LINKEDIN_VERSION"),
	}
}

// draftReplies finds unanswered comments, drafts a reply to each, and appends
// them to --output. It prints a one-line JSON summary; nothing is posted.
func draftReplies(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("comments draft", flag.ContinueOnError)
	output := flags.String("output", "", "reply file to write or append to, for example content/replies/2026-03-24.json")
	var knownDirs dirList
	flags.Var(&knownDirs, "known-dir", "directory of earlier reply files; comments already in one are not drafted again (repeatable)")
	publishResults := flags.String("publish-results", "", "directory of publish result files naming the LinkedIn posts to check")
	repoRoot := flags.String("repo-root", ".", "repository root that bundle paths in publish results are relative to")
	platforms := flags.String("platforms", "devto,linkedin", "comma-separated: devto,linkedin")
	days := flags.Int("days", 30, "check DEV articles published within this many days")
	limit := flags.Int("max", 25, "draft at most this many replies per run")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *output == "" {
		return errors.New("--output is required")
	}
	known, err := comments.Known(knownDirs...)
	if err != nil {
		return err
	}

	client := comments.NewClient(nil)
	summary := map[string]any{"file": "", "drafted": 0, "skipped": 0, "undrafted": 0, "linkedin": "not checked", "devto": "not checked"}
	var pending []comments.Reply
	for _, platform := range strings.Split(*platforms, ",") {
		switch strings.TrimSpace(platform) {
		case comments.PlatformDEV:
			found, err := client.PendingDEV(ctx, os.Getenv("DEVTO_API_KEY"), time.Now().UTC().AddDate(0, 0, -*days))
			if err != nil {
				return err
			}
			summary["devto"] = "ok"
			pending = append(pending, found...)
		case comments.PlatformLinkedIn:
			posts, err := linkedInPosts(*publishResults, *repoRoot)
			if err != nil {
				return err
			}
			if len(posts) == 0 {
				summary["linkedin"] = "no recent posts on record"
				continue
			}
			found, err := client.PendingLinkedIn(ctx, linkedInAuth(), posts)
			// LinkedIn must not take DEV down with it: report and carry on.
			if err != nil {
				fmt.Fprintln(os.Stderr, "content: warning: LinkedIn comments not checked:", err)
				summary["linkedin"] = "unreadable"
				if !errors.Is(err, comments.ErrLinkedInRead) {
					summary["linkedin"] = "error"
				}
				continue
			}
			summary["linkedin"] = fmt.Sprintf("ok (%d posts)", len(posts))
			pending = append(pending, found...)
		case "":
		default:
			return fmt.Errorf("unsupported platform %q", platform)
		}
	}

	fresh := pending[:0]
	for _, reply := range pending {
		if !known[comments.Key(reply)] && len(fresh) < *limit {
			known[comments.Key(reply)] = true
			fresh = append(fresh, reply)
		}
	}
	if len(fresh) > 0 {
		drafted, undrafted, err := comments.NewDrafter(llmanthropic.New()).Draft(ctx, fresh)
		if err != nil {
			return err
		}
		// These stay out of the reply file, so the next run tries them again.
		for _, failure := range undrafted {
			fmt.Fprintf(os.Stderr, "content: warning: %d comment(s) on %s not drafted: %v; the model sent: %q\n", failure.Comments, failure.PostID, failure.Err, failure.Response)
			summary["undrafted"] = summary["undrafted"].(int) + failure.Comments
		}
		if len(drafted) == 0 {
			return json.NewEncoder(os.Stdout).Encode(summary)
		}
		file := comments.File{CreatedAt: time.Now().UTC().Format(time.RFC3339)}
		if existing, err := comments.ReadFile(*output); err == nil {
			file = existing
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		skipped := 0
		for _, reply := range drafted {
			if reply.Reply == "" {
				skipped++
			}
		}
		file.Replies = append(file.Replies, drafted...)
		if err := os.MkdirAll(filepath.Dir(*output), 0o755); err != nil {
			return err
		}
		raw, err := json.MarshalIndent(file, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*output, append(raw, '\n'), 0o644); err != nil {
			return err
		}
		summary["file"], summary["drafted"], summary["skipped"] = *output, len(drafted)-skipped, skipped
	}
	return json.NewEncoder(os.Stdout).Encode(summary)
}

// dirList is a flag that may be given more than once.
type dirList []string

func (dirs *dirList) String() string { return strings.Join(*dirs, ",") }

func (dirs *dirList) Set(value string) error {
	if value != "" {
		*dirs = append(*dirs, value)
	}
	return nil
}

// linkedInPosts reads the publish result files the publish workflows keep:
// {"file": "<bundle path>", "results": [<publisher.Result>...]}.
func linkedInPosts(dir, repoRoot string) ([]comments.Post, error) {
	if dir == "" {
		return nil, nil
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var posts []comments.Post
	seen := map[string]bool{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var record struct {
			File    string             `json:"file"`
			Results []publisher.Result `json:"results"`
		}
		if err := json.Unmarshal(raw, &record); err != nil {
			fmt.Fprintf(os.Stderr, "content: warning: ignoring %s: %v\n", path, err)
			continue
		}
		for _, result := range record.Results {
			if result.Platform != "linkedin" || result.ID == "" || seen[result.ID] {
				continue
			}
			seen[result.ID] = true
			post := comments.Post{URN: result.ID, URL: result.URL}
			if record.File != "" && filepath.IsLocal(filepath.FromSlash(record.File)) {
				if bundle, err := readBundle(filepath.Join(repoRoot, filepath.FromSlash(record.File))); err == nil {
					post.Title, post.Text = bundle.Title, bundle.LinkedIn
				}
			}
			posts = append(posts, post)
		}
	}
	return posts, nil
}

// postReplies posts the approved LinkedIn replies in a reply file. DEV
// replies in the same file are posted by scripts/devto-reply.mjs.
func postReplies(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("comments post", flag.ContinueOnError)
	file := flags.String("file", "", "approved reply file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return errors.New("--file is required")
	}
	replies, err := comments.ReadFile(*file)
	if err != nil {
		return err
	}
	client := comments.NewClient(nil)
	posted, already, superseded, failed := 0, 0, 0, 0
	for _, reply := range replies.Replies {
		if reply.Platform != comments.PlatformLinkedIn || strings.TrimSpace(reply.Reply) == "" {
			continue
		}
		outcome, err := client.PostLinkedIn(ctx, linkedInAuth(), reply)
		switch {
		case err != nil:
			failed++
			fmt.Fprintf(os.Stderr, "content: reply to %s failed: %v\n", reply.CommentID, err)
		case outcome == comments.Posted:
			posted++
		case outcome == comments.Superseded:
			// Not a failure: the newer comment gets its own draft on the
			// next comment check.
			superseded++
			fmt.Fprintf(os.Stderr, "content: reply to %s not posted: the thread has newer comments, so it would read as an answer to the wrong one\n", reply.CommentID)
		default:
			already++
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]int{"posted": posted, "already_answered": already, "superseded": superseded, "failed": failed}); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d LinkedIn replies failed", failed)
	}
	return nil
}
