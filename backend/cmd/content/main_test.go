package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"neeraj-portfolio/backend/internal/comments"
	"neeraj-portfolio/backend/internal/content"
)

// The CLI talks to DEV, LinkedIn and the model by their real hosts, through
// clients that use http.DefaultTransport. These tests swap that transport for
// one that answers per host, so the commands run exactly as shipped and
// nothing leaves the machine.

type call struct {
	Method, Host, Path, Query, Body string
	Header                          http.Header
}

type fakeWeb struct {
	t        *testing.T
	mu       sync.Mutex
	calls    []call
	handlers map[string]func(call) (int, string)
}

func (web *fakeWeb) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	if request.Body != nil {
		body, _ = io.ReadAll(request.Body)
	}
	// EscapedPath keeps LinkedIn URNs as the client sent them.
	made := call{
		Method: request.Method, Host: request.URL.Host, Path: request.URL.EscapedPath(),
		Query: request.URL.RawQuery, Body: string(body), Header: request.Header,
	}
	web.mu.Lock()
	web.calls = append(web.calls, made)
	handler := web.handlers[made.Host]
	web.mu.Unlock()
	if handler == nil {
		web.t.Errorf("unexpected request to %s %s%s", made.Method, made.Host, made.Path)
		return nil, fmt.Errorf("no fake for host %s", made.Host)
	}
	status, reply := handler(made)
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Request: request,
		Header: http.Header{"Content-Type": []string{"application/json"}},
		Body:   io.NopCloser(strings.NewReader(reply)),
	}, nil
}

func (web *fakeWeb) to(host string) []call {
	web.mu.Lock()
	defer web.mu.Unlock()
	var made []call
	for _, c := range web.calls {
		if c.Host == host {
			made = append(made, c)
		}
	}
	return made
}

const (
	devHost      = "dev.to"
	linkedInHost = "api.linkedin.com"
	modelHost    = "api.anthropic.com"
)

func newFakeWeb(t *testing.T) *fakeWeb {
	t.Helper()
	web := &fakeWeb{t: t, handlers: map[string]func(call) (int, string){}}
	original := http.DefaultTransport
	http.DefaultTransport = web
	t.Cleanup(func() { http.DefaultTransport = original })
	// Credentials are placeholders; an empty value means "not configured".
	for _, name := range []string{"DEVTO_API_KEY", "ANTHROPIC_API_KEY", "LINKEDIN_ACCESS_TOKEN"} {
		t.Setenv(name, "test-"+strings.ToLower(name))
	}
	t.Setenv("LINKEDIN_AUTHOR_URN", author)
	t.Setenv("LINKEDIN_VERSION", "202601")
	t.Setenv("ANTHROPIC_MODEL", "")
	return web
}

// modelSays makes the model answer every request with the given texts in
// turn, repeating the last one.
func (web *fakeWeb) modelSays(texts ...string) {
	next := 0
	web.handlers[modelHost] = func(call) (int, string) {
		text := texts[min(next, len(texts)-1)]
		next++
		reply, _ := json.Marshal(map[string]any{
			"content": []map[string]string{{"type": "text", "text": text}}, "stop_reason": "end_turn",
		})
		return http.StatusOK, string(reply)
	}
}

// capture runs the CLI and returns what it printed to stdout.
func capture(t *testing.T, args ...string) (string, error) {
	t.Helper()
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	printed := make(chan string)
	go func() {
		var buffer bytes.Buffer
		_, _ = io.Copy(&buffer, reader)
		printed <- buffer.String()
	}()
	runErr := run(context.Background(), args)
	os.Stdout = original
	writer.Close()
	return <-printed, runErr
}

func writeFile(t *testing.T, path string, value any) string {
	t.Helper()
	raw, ok := value.(string)
	if !ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(encoded)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readJSON[T any](t *testing.T, raw string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	return value
}

func TestRunRejectsUnknownCommands(t *testing.T) {
	for _, args := range [][]string{nil, {"deploy"}, {"comments"}, {"comments", "delete"}} {
		if _, err := capture(t, args...); err == nil {
			t.Errorf("run(%v) succeeded, want a usage error", args)
		}
	}
	for _, args := range [][]string{{"publish"}, {"render"}, {"comments", "draft"}, {"comments", "post"}} {
		if _, err := capture(t, args...); err == nil || !strings.Contains(err.Error(), "required") {
			t.Errorf("run(%v) error = %v, want a missing-flag error", args, err)
		}
	}
	if _, err := capture(t, "generate", "--type", "video"); err == nil || !strings.Contains(err.Error(), "unsupported --type") {
		t.Errorf("generate --type video: error = %v", err)
	}
}

// ── generate ────────────────────────────────────────────────────────────────

func modelBundle(title, slug string) string {
	raw, _ := json.Marshal(map[string]any{
		"title": title, "slug": slug,
		"description":      "A practical deep dive into what happened in production and what changed afterwards.",
		"tags":             []string{"Golang", "AWS", "career"},
		"ai_disclosure":    "no_ai",
		"article_markdown": "This article body is intentionally longer than one hundred characters so the bundle passes validation in the tests.",
		"linkedin_post":    "LinkedIn copy", "social_post": "Social copy {{CANONICAL_URL}}",
	})
	return string(raw)
}

func TestGenerateWritesTheBundle(t *testing.T) {
	web := newFakeWeb(t)
	web.modelSays(modelBundle("Why our ECS workers scaled to forty tasks", "ecs-workers-overshoot"))
	output := filepath.Join(t.TempDir(), "drafts", "2026-03-24.json")
	note := writeFile(t, filepath.Join(t.TempDir(), "note.md"), "p99 went from 80ms to 2s after the deploy on Tuesday")

	printed, err := capture(t, "generate", "--topic", "autoscaling", "--note-file", note, "--output", output)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(printed) != output {
		t.Errorf("printed %q, want the output path", printed)
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	bundle := readJSON[content.Bundle](t, string(raw))
	if bundle.Slug != "ecs-workers-overshoot" || bundle.Article == "" {
		t.Errorf("unexpected bundle: %+v", bundle)
	}
	// The pipeline labels the article, whatever the model claimed.
	if bundle.AIDisclosure != content.DefaultAIDisclosure {
		t.Errorf("ai_disclosure = %q, want %q", bundle.AIDisclosure, content.DefaultAIDisclosure)
	}
	asked := web.to(modelHost)
	if len(asked) != 1 || !strings.Contains(asked[0].Body, "p99 went from 80ms to 2s") {
		t.Errorf("the note did not reach the model: %d requests", len(asked))
	}
	if asked[0].Header.Get("x-api-key") != "test-anthropic_api_key" {
		t.Errorf("model request used key %q", asked[0].Header.Get("x-api-key"))
	}
}

func TestGenerateRetriesAndThenRejectsARepeatedTopic(t *testing.T) {
	recent := t.TempDir()
	earlier := content.Bundle{
		Title: "Why our ECS workers scaled to forty tasks", Slug: "ecs-workers-scaled-forty-tasks", Type: "blog",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	writeFile(t, filepath.Join(recent, "earlier.json"), earlier)

	t.Run("a different subject on the second attempt is kept", func(t *testing.T) {
		web := newFakeWeb(t)
		web.modelSays(
			modelBundle("Why our ECS workers scaled to forty tasks again", "ecs-workers-scaled-forty-tasks-again"),
			modelBundle("Goroutine leaks behind a slow Postgres pool", "goroutine-leaks-postgres-pool"),
		)
		output := filepath.Join(t.TempDir(), "draft.json")
		if _, err := capture(t, "generate", "--topic", "anything", "--recent-dir", recent, "--output", output); err != nil {
			t.Fatal(err)
		}
		asked := web.to(modelHost)
		if len(asked) != 2 {
			t.Fatalf("model asked %d times, want 2", len(asked))
		}
		if !strings.Contains(asked[1].Body, "must not be written about again") || !strings.Contains(asked[1].Body, earlier.Title) {
			t.Error("the second attempt did not name the subject to avoid")
		}
		raw, _ := os.ReadFile(output)
		if got := readJSON[content.Bundle](t, string(raw)).Slug; got != "goroutine-leaks-postgres-pool" {
			t.Errorf("kept %q", got)
		}
	})

	t.Run("three repeats fail with the repeated-topic error and write nothing", func(t *testing.T) {
		web := newFakeWeb(t)
		web.modelSays(modelBundle("Why our ECS workers scaled to forty tasks again", "ecs-workers-scaled-forty-tasks-again"))
		output := filepath.Join(t.TempDir(), "draft.json")
		_, err := capture(t, "generate", "--topic", "anything", "--recent-dir", recent, "--output", output)
		// main turns this error into exit code 3, which the draft workflow
		// reads as "skip today", not "failed".
		if !errors.Is(err, errRepeatedTopic) {
			t.Fatalf("error = %v, want errRepeatedTopic", err)
		}
		if got := len(web.to(modelHost)); got != repeatAttempts {
			t.Errorf("model asked %d times, want %d", got, repeatAttempts)
		}
		if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
			t.Error("a repeated draft was written")
		}
	})

	t.Run("bundles older than the window do not count", func(t *testing.T) {
		web := newFakeWeb(t)
		web.modelSays(modelBundle("Why our ECS workers scaled to forty tasks again", "ecs-workers-scaled-forty-tasks-again"))
		old := t.TempDir()
		stale := earlier
		stale.CreatedAt = time.Now().UTC().AddDate(0, 0, -200).Format(time.RFC3339)
		writeFile(t, filepath.Join(old, "old.json"), stale)
		output := filepath.Join(t.TempDir(), "draft.json")
		if _, err := capture(t, "generate", "--topic", "anything", "--recent-dir", old, "--repeat-days", "90", "--output", output); err != nil {
			t.Fatal(err)
		}
	})
}

// ── publish ─────────────────────────────────────────────────────────────────

func blogBundle() content.Bundle {
	return content.Bundle{
		Title: "Why our ECS workers scaled to forty tasks", Slug: "ecs-workers-overshoot", Type: "blog",
		Description: "What happened in production.", Tags: []string{"aws", "go"},
		Article: "# Why our ECS workers scaled to forty tasks\n\nBody.", LinkedIn: "Post {{CANONICAL_URL}}", Social: "Short {{CANONICAL_URL}}",
	}
}

func (web *fakeWeb) devAccepts() {
	web.handlers[devHost] = func(made call) (int, string) {
		level := readJSON[struct {
			Article struct {
				Level string `json:"ai_disclosure_level"`
			} `json:"article"`
		}](web.t, made.Body).Article.Level
		return http.StatusCreated, fmt.Sprintf(`{"id":77,"url":"https://dev.to/author/post","ai_disclosure_level":%q}`, level)
	}
}

func TestPublishSendsADraftToDEVUntilApproved(t *testing.T) {
	file := writeFile(t, filepath.Join(t.TempDir(), "content", "drafts", "post.json"), blogBundle())

	for _, test := range []struct {
		args      []string
		published bool
	}{
		{[]string{"publish", "--file", file}, false},
		{[]string{"publish", "--file", file, "--approve"}, true},
	} {
		web := newFakeWeb(t)
		web.devAccepts()
		printed, err := capture(t, test.args...)
		if err != nil {
			t.Fatal(err)
		}
		sent := web.to(devHost)
		if len(sent) != 1 || sent[0].Method != http.MethodPost || sent[0].Path != "/api/articles" {
			t.Fatalf("DEV calls: %+v", sent)
		}
		article := readJSON[struct {
			Article map[string]any `json:"article"`
		}](t, sent[0].Body).Article
		if article["published"] != test.published {
			t.Errorf("%v: published = %v, want %v", test.args, article["published"], test.published)
		}
		// A bundle file without a level is still a pipeline article.
		if article["ai_disclosure_level"] != content.DefaultAIDisclosure {
			t.Errorf("ai_disclosure_level = %v", article["ai_disclosure_level"])
		}
		if article["canonical_url"] != "https://neerajsinghi.com/blogs/ecs-workers-overshoot" {
			t.Errorf("canonical_url = %v", article["canonical_url"])
		}
		if strings.HasPrefix(fmt.Sprint(article["body_markdown"]), "# ") {
			t.Error("the article's own title heading was sent to DEV")
		}
		if sent[0].Header.Get("api-key") != "test-devto_api_key" {
			t.Errorf("api-key header = %q", sent[0].Header.Get("api-key"))
		}
		results := readJSON[[]map[string]any](t, printed)
		if len(results) != 1 || results[0]["platform"] != "devto" || results[0]["draft"] != !test.published || results[0]["warning"] != nil {
			t.Errorf("printed results: %s", printed)
		}
	}
}

func TestPublishKeepsCareerPostsOffDEV(t *testing.T) {
	web := newFakeWeb(t)
	web.devAccepts()
	bundle := blogBundle()
	bundle.Tags = []string{"career", "go"}
	file := writeFile(t, filepath.Join(t.TempDir(), "content", "drafts", "post.json"), bundle)

	printed, err := capture(t, "publish", "--file", file, "--platforms", "devto,linkedin")
	if err != nil {
		t.Fatal(err)
	}
	// DEV is skipped for the tag, LinkedIn because --approve is missing.
	if len(web.to(devHost)) != 0 || len(web.to(linkedInHost)) != 0 {
		t.Errorf("published anyway: %+v", web.calls)
	}
	if got := readJSON[[]any](t, printed); len(got) != 0 {
		t.Errorf("results = %s, want none", printed)
	}
}

func TestPublishStopsOnErrors(t *testing.T) {
	file := writeFile(t, filepath.Join(t.TempDir(), "content", "drafts", "post.json"), blogBundle())

	web := newFakeWeb(t)
	if _, err := capture(t, "publish", "--file", file, "--platforms", "medium"); err == nil || !strings.Contains(err.Error(), "unsupported platform") {
		t.Errorf("unknown platform: error = %v", err)
	}

	web.handlers[devHost] = func(call) (int, string) {
		return http.StatusUnprocessableEntity, `{"error":"Title has already been taken"}`
	}
	if _, err := capture(t, "publish", "--file", file, "--approve"); err == nil || !strings.Contains(err.Error(), "publish DEV article") {
		t.Errorf("DEV refusal: error = %v", err)
	}

	bad := blogBundle()
	bad.AIDisclosure = "mostly human"
	badFile := writeFile(t, filepath.Join(t.TempDir(), "content", "drafts", "bad.json"), bad)
	before := len(web.to(devHost))
	if _, err := capture(t, "publish", "--file", badFile, "--approve"); err == nil || !strings.Contains(err.Error(), "ai_disclosure") {
		t.Errorf("unknown disclosure: error = %v", err)
	}
	if len(web.to(devHost)) != before {
		t.Error("DEV was called with an unknown disclosure level")
	}

	if _, err := capture(t, "publish", "--file", filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("a missing bundle file did not fail")
	}
}

func TestRootForDefaultsToTwoDirectoriesAboveTheBundle(t *testing.T) {
	if got := rootFor("", filepath.Join("repo", "content", "drafts", "post.json")); got != "repo" {
		t.Errorf("rootFor = %q, want repo", got)
	}
	if got := rootFor("elsewhere", filepath.Join("repo", "content", "drafts", "post.json")); got != "elsewhere" {
		t.Errorf("rootFor with override = %q", got)
	}
}

// ── comments draft ──────────────────────────────────────────────────────────

const author = "urn:li:person:me"

// devComments serves one recent article with two unanswered comments.
func (web *fakeWeb) devComments() {
	web.handlers[devHost] = func(made call) (int, string) {
		switch made.Path {
		case "/api/users/me":
			return http.StatusOK, `{"username":"author"}`
		case "/api/articles/me/published":
			return http.StatusOK, fmt.Sprintf(`[{"id":1,"title":"Fresh","description":"About queues","url":"https://dev.to/author/fresh","comments_count":2,"published_at":%q}]`,
				time.Now().UTC().Format(time.RFC3339))
		case "/api/comments":
			return http.StatusOK, `[
				{"id_code":"aa","body_html":"<p>Why not a mutex?</p>","user":{"username":"ann","name":"Ann"},"children":[]},
				{"id_code":"bb","body_html":"<p>Buy followers at example.test</p>","user":{"username":"spam"},"children":[]}]`
		}
		return http.StatusNotFound, `{}`
	}
}

func TestCommentsDraftWritesRepliesAndSkipsKnownComments(t *testing.T) {
	web := newFakeWeb(t)
	web.devComments()
	web.modelSays(`[{"n":1,"reply":"A mutex works until the map is read on every request."},{"n":2,"reply":"","skip_reason":"spam"}]`)
	dir := t.TempDir()
	output := filepath.Join(dir, "replies", "2026-03-24.json")

	printed, err := capture(t, "comments", "draft", "--platforms", "devto", "--output", output)
	if err != nil {
		t.Fatal(err)
	}
	summary := readJSON[map[string]any](t, printed)
	if summary["drafted"] != float64(1) || summary["skipped"] != float64(1) || summary["devto"] != "ok" || summary["linkedin"] != "not checked" || summary["file"] != output {
		t.Errorf("summary: %s", printed)
	}
	file, err := comments.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Replies) != 2 || file.Replies[0].CommentID != "aa" || !strings.Contains(file.Replies[0].Reply, "mutex") {
		t.Fatalf("replies: %+v", file.Replies)
	}
	if file.Replies[1].Reply != "" || file.Replies[1].Note != "spam" {
		t.Errorf("the spam comment was not left unanswered with a note: %+v", file.Replies[1])
	}
	if file.Replies[0].CommentURL != "https://dev.to/ann/comment/aa" {
		t.Errorf("comment_url = %q", file.Replies[0].CommentURL)
	}
	asked := web.to(modelHost)
	if len(asked) != 1 || !strings.Contains(asked[0].Body, "Why not a mutex?") || !strings.Contains(asked[0].Body, "About queues") {
		t.Errorf("the model did not get the comment and the post: %d requests", len(asked))
	}

	// Both comments are now on record, so a second run drafts nothing and
	// does not call the model. --known-dir may be given more than once.
	printed, err = capture(t, "comments", "draft", "--platforms", "devto", "--output", filepath.Join(dir, "replies", "next.json"),
		"--known-dir", filepath.Join(dir, "missing"), "--known-dir", filepath.Join(dir, "replies"))
	if err != nil {
		t.Fatal(err)
	}
	if summary := readJSON[map[string]any](t, printed); summary["drafted"] != float64(0) || summary["file"] != "" {
		t.Errorf("second run summary: %s", printed)
	}
	if len(web.to(modelHost)) != 1 {
		t.Error("the model was asked again about comments already drafted")
	}
	if _, err := os.Stat(filepath.Join(dir, "replies", "next.json")); !errors.Is(err, os.ErrNotExist) {
		t.Error("an empty reply file was written")
	}
}

func TestCommentsDraftAppendsToAnOpenBatchAndHonoursMax(t *testing.T) {
	web := newFakeWeb(t)
	web.devComments()
	web.modelSays(`[{"n":1,"reply":"Because the map is read far more often than written."}]`)
	output := filepath.Join(t.TempDir(), "replies", "open.json")
	writeFile(t, output, comments.File{CreatedAt: "2026-03-01T00:00:00Z", Replies: []comments.Reply{
		{Platform: comments.PlatformDEV, PostID: "9", CommentID: "zz", Comment: "Earlier", Reply: "Earlier reply"},
	}})

	if _, err := capture(t, "comments", "draft", "--platforms", "devto", "--output", output, "--max", "1"); err != nil {
		t.Fatal(err)
	}
	file, err := comments.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Replies) != 2 || file.Replies[0].CommentID != "zz" || file.Replies[1].CommentID != "aa" || file.CreatedAt != "2026-03-01T00:00:00Z" {
		t.Errorf("the open batch was not extended in place: %+v", file)
	}
}

func TestCommentsDraftCarriesOnWhenLinkedInCannotBeRead(t *testing.T) {
	web := newFakeWeb(t)
	web.devComments()
	web.modelSays(`[{"n":1,"reply":"A mutex works until the map is read on every request."},{"n":2,"reply":"","skip_reason":"spam"}]`)
	web.handlers[linkedInHost] = func(call) (int, string) { return http.StatusForbidden, `{"message":"Not enough permissions"}` }
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "content", "drafts", "post.json"), blogBundle())
	results := filepath.Join(root, "results")
	writeFile(t, filepath.Join(results, "a.json"), `{"file":"content/drafts/post.json","results":[{"platform":"linkedin","id":"urn:li:share:1","url":"https://linkedin.example/1"}]}`)
	output := filepath.Join(root, "replies", "out.json")

	printed, err := capture(t, "comments", "draft", "--output", output, "--publish-results", results, "--repo-root", root)
	if err != nil {
		t.Fatalf("a LinkedIn read failure took the whole run down: %v", err)
	}
	summary := readJSON[map[string]any](t, printed)
	if summary["linkedin"] != "unreadable" || summary["devto"] != "ok" || summary["drafted"] != float64(1) {
		t.Errorf("summary: %s", printed)
	}

	// With no publish results there is nothing on LinkedIn to check.
	printed, err = capture(t, "comments", "draft", "--platforms", "linkedin", "--output", filepath.Join(root, "replies", "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	if summary := readJSON[map[string]any](t, printed); summary["linkedin"] != "no recent posts on record" {
		t.Errorf("summary: %s", printed)
	}
}

func TestCommentsDraftLeavesAnUnreadableModelAnswerForTheNextRun(t *testing.T) {
	web := newFakeWeb(t)
	web.devComments()
	web.modelSays("I cannot tell what these comments refer to.")
	output := filepath.Join(t.TempDir(), "replies", "out.json")

	printed, err := capture(t, "comments", "draft", "--platforms", "devto", "--output", output)
	if err != nil {
		t.Fatalf("an unreadable model answer took the whole run down: %v", err)
	}
	summary := readJSON[map[string]any](t, printed)
	if summary["drafted"] != float64(0) || summary["skipped"] != float64(0) || summary["undrafted"] != float64(2) || summary["file"] != "" {
		t.Errorf("summary: %s", printed)
	}
	if len(web.to(modelHost)) != 2 {
		t.Errorf("want one retry, got %d model requests", len(web.to(modelHost)))
	}
	// Nothing is recorded, so the comments are still new on the next run.
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Error("a reply file was written for comments that were not drafted")
	}
}

func TestLinkedInPostsReadsPublishResults(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	// A real bundle that sits outside the repository root.
	writeFile(t, filepath.Join(parent, "outside.json"), blogBundle())
	writeFile(t, filepath.Join(root, "content", "drafts", "post.json"), blogBundle())
	results := filepath.Join(root, "results")
	writeFile(t, filepath.Join(results, "a.json"), `{"file":"content/drafts/post.json","results":[
		{"platform":"devto","id":"77"},
		{"platform":"linkedin","id":"urn:li:share:1","url":"https://linkedin.example/1"},
		{"platform":"linkedin","id":""}]}`)
	// The same post published again, a bundle path that escapes the
	// repository, and a file that is not JSON.
	writeFile(t, filepath.Join(results, "b.json"), `{"file":"../outside.json","results":[
		{"platform":"linkedin","id":"urn:li:share:1"},
		{"platform":"linkedin","id":"urn:li:share:2"}]}`)
	writeFile(t, filepath.Join(results, "c.json"), `not json`)

	posts, err := linkedInPosts(results, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(posts) != 2 {
		t.Fatalf("posts: %+v", posts)
	}
	if posts[0].URN != "urn:li:share:1" || posts[0].Title != blogBundle().Title || posts[0].Text == "" || posts[0].URL != "https://linkedin.example/1" {
		t.Errorf("first post: %+v", posts[0])
	}
	if posts[1].URN != "urn:li:share:2" || posts[1].Title != "" || posts[1].Text != "" {
		t.Errorf("a bundle outside the repository was read: %+v", posts[1])
	}
	if none, err := linkedInPosts("", root); err != nil || none != nil {
		t.Errorf("no directory: %v, %v", none, err)
	}
}

func TestDirListCollectsRepeatedFlags(t *testing.T) {
	var dirs dirList
	for _, value := range []string{"a", "", "b"} {
		if err := dirs.Set(value); err != nil {
			t.Fatal(err)
		}
	}
	if dirs.String() != "a,b" {
		t.Errorf("dirs = %q", dirs.String())
	}
}

// ── comments post ───────────────────────────────────────────────────────────

func TestCommentsPostPostsOnlyWhatStillFits(t *testing.T) {
	web := newFakeWeb(t)
	const fresh, answered, moved, broken = "urn:li:comment:(urn:li:activity:9,1)", "urn:li:comment:(urn:li:activity:9,2)", "urn:li:comment:(urn:li:activity:9,3)", "urn:li:comment:(urn:li:activity:9,4)"
	threads := map[string]string{
		fresh:    `{"elements":[]}`,
		answered: fmt.Sprintf(`{"elements":[{"actor":%q,"commentUrn":"urn:c:20","created":{"time":5}}]}`, author),
		moved: fmt.Sprintf(`{"elements":[
			{"actor":%q,"commentUrn":"urn:c:30","created":{"time":5}},
			{"actor":"urn:li:person:a","commentUrn":"urn:c:31","created":{"time":6}},
			{"actor":"urn:li:person:b","commentUrn":"urn:c:32","created":{"time":7}}]}`, author),
	}
	web.handlers[linkedInHost] = func(made call) (int, string) {
		if made.Method == http.MethodPost {
			return http.StatusCreated, `{}`
		}
		for urn, body := range threads {
			if strings.Contains(made.Path, pathEscape(urn)) {
				return http.StatusOK, body
			}
		}
		return http.StatusInternalServerError, `{"message":"boom"}`
	}
	reply := func(parent, comment, text string) comments.Reply {
		return comments.Reply{
			Platform: comments.PlatformLinkedIn, PostID: "urn:li:share:1", Object: "urn:li:activity:9",
			ParentID: parent, CommentID: comment, Comment: "Question", Reply: text,
		}
	}
	file := writeFile(t, filepath.Join(t.TempDir(), "replies.json"), comments.File{Replies: []comments.Reply{
		reply(fresh, fresh, "Posted reply"),
		reply(answered, answered, "Already answered"),
		reply(moved, "urn:c:31", "Thread moved on"),
		reply(fresh, fresh, ""), // declined: never posted
		{Platform: comments.PlatformDEV, CommentID: "aa", Reply: "Posted by the browser script, not here"},
	}})

	printed, err := capture(t, "comments", "post", "--file", file)
	if err != nil {
		t.Fatal(err)
	}
	counts := readJSON[map[string]int](t, printed)
	if counts["posted"] != 1 || counts["already_answered"] != 1 || counts["superseded"] != 1 || counts["failed"] != 0 {
		t.Errorf("counts: %s", printed)
	}
	var created []call
	for _, made := range web.to(linkedInHost) {
		if made.Method == http.MethodPost {
			created = append(created, made)
		}
	}
	if len(created) != 1 {
		t.Fatalf("created %d comments, want 1", len(created))
	}
	body := readJSON[map[string]any](t, created[0].Body)
	if body["parentComment"] != fresh || body["actor"] != author || body["object"] != "urn:li:activity:9" {
		t.Errorf("created comment: %s", created[0].Body)
	}
	if text := body["message"].(map[string]any)["text"]; text != "Posted reply" {
		t.Errorf("posted text %q", text)
	}
	if len(web.to(devHost)) != 0 {
		t.Error("the DEV reply was handled by the CLI")
	}

	// One failure fails the command, after the rest have been tried.
	failing := writeFile(t, filepath.Join(t.TempDir(), "failing.json"), comments.File{Replies: []comments.Reply{
		reply(broken, broken, "Cannot read this thread"),
		reply(fresh, fresh, "Posted reply"),
	}})
	printed, err = capture(t, "comments", "post", "--file", failing)
	if err == nil || !strings.Contains(err.Error(), "1 LinkedIn replies failed") {
		t.Errorf("error = %v, want one failure reported", err)
	}
	if counts := readJSON[map[string]int](t, printed); counts["failed"] != 1 || counts["posted"] != 1 {
		t.Errorf("counts after a failure: %s", printed)
	}
}

// pathEscape matches how the comments client writes a URN into a URL path.
func pathEscape(urn string) string {
	replacer := strings.NewReplacer(":", "%3A", "(", "%28", ")", "%29", ",", "%2C")
	return replacer.Replace(urn)
}
