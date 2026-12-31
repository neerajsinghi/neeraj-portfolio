package comments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"neeraj-portfolio/backend/internal/llm"
)

func TestPendingDEVSkipsAnsweredAndOwnComments(t *testing.T) {
	limited := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/users/me":
			fmt.Fprint(writer, `{"username":"neeraj"}`)
		case request.URL.Path == "/articles/me/published":
			fmt.Fprintf(writer, `[
				{"id":1,"title":"Fresh","url":"https://dev.to/neeraj/fresh","comments_count":4,"published_at":%q},
				{"id":2,"title":"Old","url":"https://dev.to/neeraj/old","comments_count":9,"published_at":"2020-01-01T00:00:00Z"},
				{"id":3,"title":"Quiet","url":"https://dev.to/neeraj/quiet","comments_count":0,"published_at":%q}]`,
				time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
		case request.URL.Path == "/comments" && request.URL.Query().Get("a_id") == "1":
			// The first read is rate limited; it must be retried, not fatal.
			if limited++; limited == 1 {
				http.Error(writer, "Retry later", http.StatusTooManyRequests)
				return
			}
			fmt.Fprint(writer, `[
				{"id_code":"aa","body_html":"<p>Why not a mutex &amp; a map?</p>","user":{"username":"reader","name":"Reader One"},"children":[]},
				{"id_code":"bb","body_html":"<p>Answered already</p>","user":{"username":"other"},"children":[
					{"id_code":"cc","body_html":"<p>Thanks</p>","user":{"username":"Neeraj"},"children":[
						{"id_code":"dd","body_html":"<p>Follow-up<br>question</p>","user":{"username":"other"},"children":[]}]}]},
				{"id_code":"ee","body_html":"","user":{"username":""},"children":[]}]`)
		default:
			t.Errorf("unexpected request %s", request.URL)
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := NewClient(server.Client())
	client.DEVBase = server.URL
	client.DEVPause, client.DEVBackoff = 0, time.Millisecond

	pending, err := client.PendingDEV(context.Background(), "key", time.Now().AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("want 2 pending comments, got %d: %+v", len(pending), pending)
	}
	if pending[0].CommentID != "aa" || pending[0].Comment != "Why not a mutex & a map?" || pending[0].Author != "Reader One" {
		t.Errorf("unexpected first comment: %+v", pending[0])
	}
	if pending[0].CommentURL != "https://dev.to/reader/comment/aa" {
		t.Errorf("unexpected comment URL %q", pending[0].CommentURL)
	}
	if pending[1].CommentID != "dd" || pending[1].Comment != "Follow-up\nquestion" {
		t.Errorf("unexpected second comment: %+v", pending[1])
	}
	// The follow-up carries the conversation above it; a top-level comment has none.
	want := []Earlier{{Author: "other", Text: "Answered already"}, {Author: "Neeraj", Text: "Thanks", Mine: true}}
	if len(pending[0].Thread) != 0 || fmt.Sprint(pending[1].Thread) != fmt.Sprint(want) {
		t.Errorf("threads = %+v and %+v, want none and %+v", pending[0].Thread, pending[1].Thread, want)
	}
}

const (
	me   = "urn:li:person:me"
	post = "urn:li:share:1"
	top1 = "urn:li:comment:(urn:li:activity:9,1)"
	top2 = "urn:li:comment:(urn:li:activity:9,2)"
	top3 = "urn:li:comment:(urn:li:activity:9,3)"
)

func linkedInServer(t *testing.T, created *[]map[string]any) *httptest.Server {
	threads := map[string]string{
		post: fmt.Sprintf(`{"elements":[
			{"actor":"urn:li:person:a","commentUrn":%q,"object":"urn:li:activity:9","message":{"text":"Unanswered"},"created":{"time":1}},
			{"actor":"urn:li:person:b","commentUrn":%q,"object":"urn:li:activity:9","message":{"text":"Answered"},"created":{"time":2},"commentsSummary":{"aggregatedTotalComments":1}},
			{"actor":"urn:li:person:c","commentUrn":%q,"object":"urn:li:activity:9","message":{"text":"Thread"},"created":{"time":3},"commentsSummary":{"aggregatedTotalComments":2}}]}`, top1, top2, top3),
		top1: `{"elements":[]}`,
		top2: fmt.Sprintf(`{"elements":[{"actor":%q,"commentUrn":"urn:li:comment:(urn:li:activity:9,20)","message":{"text":"Thanks"},"created":{"time":5}}]}`, me),
		top3: fmt.Sprintf(`{"elements":[
			{"actor":"urn:li:person:c","commentUrn":"urn:li:comment:(urn:li:activity:9,31)","message":{"text":"And another thing"},"created":{"time":9}},
			{"actor":%q,"commentUrn":"urn:li:comment:(urn:li:activity:9,30)","message":{"text":"Reply"},"created":{"time":6}}]}`, me),
	}
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		// The URN must arrive percent-encoded, colons and parentheses included.
		if strings.ContainsAny(request.URL.EscapedPath(), ":(),") {
			t.Errorf("URN not encoded in %s", request.URL.EscapedPath())
		}
		target := strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/socialActions/"), "/comments")
		if request.Method == http.MethodPost {
			var body map[string]any
			raw, _ := io.ReadAll(request.Body)
			_ = json.Unmarshal(raw, &body)
			*created = append(*created, body)
			writer.WriteHeader(http.StatusCreated)
			return
		}
		body, ok := threads[target]
		if !ok {
			http.Error(writer, `{"message":"not enough permissions"}`, http.StatusForbidden)
			return
		}
		fmt.Fprint(writer, body)
	}))
}

func TestLinkedInPendingAndPost(t *testing.T) {
	var created []map[string]any
	server := linkedInServer(t, &created)
	defer server.Close()
	client := NewClient(server.Client())
	client.LinkedInBase = server.URL
	auth := LinkedInAuth{Token: "t", AuthorURN: me, Version: "202601"}

	pending, err := client.PendingLinkedIn(context.Background(), auth, []Post{{URN: post, Text: "post text"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("want 2 pending threads, got %d: %+v", len(pending), pending)
	}
	if pending[0].ParentID != top1 || pending[0].CommentID != top1 || pending[0].Object != "urn:li:activity:9" {
		t.Errorf("unexpected first thread: %+v", pending[0])
	}
	// The newest comment in the thread is the one being answered.
	if pending[1].ParentID != top3 || pending[1].Comment != "And another thing" {
		t.Errorf("unexpected second thread: %+v", pending[1])
	}
	if len(pending[0].Thread) != 0 || len(pending[1].Thread) < 2 || pending[1].Thread[0].Mine {
		t.Errorf("threads = %+v and %+v", pending[0].Thread, pending[1].Thread)
	}
	mine := 0
	for _, earlier := range pending[1].Thread {
		if earlier.Mine {
			mine++
		}
		if earlier.Text == "And another thing" {
			t.Error("the comment being answered is repeated in its own thread")
		}
	}
	if mine == 0 {
		t.Errorf("the author's earlier reply is not marked in the thread: %+v", pending[1].Thread)
	}

	reply := pending[0]
	reply.Reply = "Good question."
	outcome, err := client.PostLinkedIn(context.Background(), auth, reply)
	if err != nil || outcome != Posted {
		t.Fatalf("post: outcome=%q err=%v", outcome, err)
	}
	if len(created) != 1 || created[0]["parentComment"] != top1 || created[0]["actor"] != me || created[0]["object"] != "urn:li:activity:9" {
		t.Errorf("unexpected create body: %+v", created)
	}

	// A thread the author already answered is never posted to again.
	answered := Reply{Platform: PlatformLinkedIn, PostID: post, ParentID: top2, Object: "urn:li:activity:9", Reply: "Again"}
	if outcome, err := client.PostLinkedIn(context.Background(), auth, answered); err != nil || outcome != AlreadyAnswered {
		t.Errorf("answered thread: outcome=%q err=%v", outcome, err)
	}
	if len(created) != 1 {
		t.Errorf("want 1 created comment, got %d", len(created))
	}

	if _, err := client.PendingLinkedIn(context.Background(), auth, []Post{{URN: "urn:li:share:404"}}); !errors.Is(err, ErrLinkedInRead) {
		t.Errorf("want ErrLinkedInRead, got %v", err)
	}
}

type fakeProvider struct{ reply string }

func (f fakeProvider) Complete(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{Content: []llm.Block{{Type: "text", Text: f.reply}}}, nil
}
func (fakeProvider) ModelName() string { return "fake" }

func TestDraftFillsRepliesAndSkips(t *testing.T) {
	provider := fakeProvider{reply: "Here you go:\n```json\n" + `[{"n":1,"reply":"Because the map is read-mostly."},{"n":2,"reply":"","skip_reason":"spam"}]` + "\n```"}
	drafted, _, err := NewDrafter(provider).Draft(context.Background(), []Reply{
		{Platform: PlatformDEV, PostID: "1", CommentID: "aa", Comment: "Why?"},
		{Platform: PlatformDEV, PostID: "1", CommentID: "bb", Comment: "Buy followers"},
		{Platform: PlatformDEV, PostID: "1", CommentID: "cc", Comment: "Not in the response"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if drafted[0].Reply != "Because the map is read-mostly." || drafted[0].Note != "" {
		t.Errorf("unexpected draft: %+v", drafted[0])
	}
	if drafted[1].Reply != "" || drafted[1].Note != "spam" {
		t.Errorf("unexpected skip: %+v", drafted[1])
	}
	if drafted[2].Reply != "" || drafted[2].Note == "" {
		t.Errorf("unexpected missing answer: %+v", drafted[2])
	}
}

// scriptedProvider answers each post with its own replies, in turn, repeating
// the last one.
type scriptedProvider struct {
	replies map[string][]string
	calls   map[string]int
}

func (s scriptedProvider) Complete(_ context.Context, request llm.Request) (llm.Response, error) {
	prompt := request.Messages[0].Content.(string)
	for marker, replies := range s.replies {
		if strings.Contains(prompt, marker) {
			reply := replies[min(s.calls[marker], len(replies)-1)]
			s.calls[marker]++
			return llm.Response{Content: []llm.Block{{Type: "text", Text: reply}}}, nil
		}
	}
	return llm.Response{}, errors.New("unexpected prompt")
}
func (scriptedProvider) ModelName() string { return "scripted" }

type recordingProvider struct{ prompt *string }

func (r recordingProvider) Complete(_ context.Context, request llm.Request) (llm.Response, error) {
	*r.prompt = request.Messages[0].Content.(string)
	return llm.Response{Content: []llm.Block{{Type: "text", Text: `[{"n":1,"reply":"a"},{"n":2,"reply":"b"}]`}}}, nil
}
func (recordingProvider) ModelName() string { return "recording" }

func TestDraftShowsTheThreadAboveAComment(t *testing.T) {
	var prompt string
	long := []Earlier{}
	for n := 0; n < maxThreadComments+2; n++ {
		long = append(long, Earlier{Author: "Ann", Text: fmt.Sprintf("earlier %d", n)})
	}
	_, _, err := NewDrafter(recordingProvider{&prompt}).Draft(context.Background(), []Reply{
		{Platform: PlatformDEV, PostID: "1", CommentID: "aa", Author: "Ann", Comment: "Good. Log the rule too.", Thread: []Earlier{
			{Author: "Ann", Text: "Keep two copies."}, {Author: "Neeraj", Text: "Agreed, I will log the mode.", Mine: true}, {Text: "From LinkedIn"},
		}},
		{Platform: PlatformDEV, PostID: "1", CommentID: "bb", Comment: "A top-level comment"},
		{Platform: PlatformDEV, PostID: "2", CommentID: "cc", Comment: "Long thread", Thread: long},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "(earlier comments omitted)\n<earlier by=reader \"Ann\">\nearlier 2\n") || strings.Contains(prompt, "earlier 1\n") {
		t.Errorf("a long thread was not cut to its newest comments:\n%s", prompt)
	}
	_, _, err = NewDrafter(recordingProvider{&prompt}).Draft(context.Background(), []Reply{
		{Platform: PlatformDEV, PostID: "1", CommentID: "aa", Author: "Ann", Comment: "Good. Log the rule too.", Thread: []Earlier{
			{Author: "Ann", Text: "Keep two copies."}, {Author: "Neeraj", Text: "Agreed, I will log the mode.", Mine: true}, {Text: "From LinkedIn"},
		}},
		{Platform: PlatformDEV, PostID: "1", CommentID: "bb", Comment: "A top-level comment"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "<thread for=\"1\">\n<earlier by=reader \"Ann\">\nKeep two copies.\n</earlier>\n<earlier by=author>\nAgreed, I will log the mode.\n</earlier>\n<earlier by=reader \"unnamed\">\nFrom LinkedIn\n</earlier>\n</thread>\n<comment n=\"1\" author=\"Ann\">\nGood. Log the rule too.\n</comment>"
	if !strings.Contains(prompt, want) {
		t.Errorf("the thread is not shown above its comment:\n%s", prompt)
	}
	if strings.Count(prompt, "<thread") != 1 {
		t.Errorf("a comment with no thread got one:\n%s", prompt)
	}
}

func TestDraftAcceptsALoneObject(t *testing.T) {
	provider := fakeProvider{reply: `{"n": 1, "reply": "Log the pair as well."}`}
	drafted, undrafted, err := NewDrafter(provider).Draft(context.Background(), []Reply{{Platform: PlatformDEV, PostID: "1", CommentID: "aa", Comment: "Log the rule too."}})
	if err != nil || len(undrafted) != 0 {
		t.Fatal(err, undrafted)
	}
	if len(drafted) != 1 || drafted[0].Reply != "Log the pair as well." {
		t.Errorf("unexpected draft: %+v", drafted)
	}
}

func TestDraftRetriesAndThenLeavesAnUnreadablePostForTheNextRun(t *testing.T) {
	provider := scriptedProvider{calls: map[string]int{}, replies: map[string][]string{
		"first post":  {"I could not tell what this refers to.", `[{"n":1,"reply":"Second attempt."}]`},
		"second post": {"Sorry, no."},
		"third post":  {`[{"n":1,"reply":"Fine."}]`},
	}}
	drafted, undrafted, err := NewDrafter(provider).Draft(context.Background(), []Reply{
		{Platform: PlatformDEV, PostID: "1", CommentID: "aa", Comment: "a", Context: "first post"},
		{Platform: PlatformDEV, PostID: "2", CommentID: "bb", Comment: "b", Context: "second post"},
		{Platform: PlatformDEV, PostID: "3", CommentID: "cc", Comment: "c", Context: "third post"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(drafted) != 2 || drafted[0].Reply != "Second attempt." || drafted[1].CommentID != "cc" || drafted[1].Reply != "Fine." {
		t.Errorf("unexpected drafts: %+v", drafted)
	}
	if len(undrafted) != 1 || undrafted[0].PostID != "2" || undrafted[0].Comments != 1 || undrafted[0].Response != "Sorry, no." {
		t.Errorf("unexpected undrafted: %+v", undrafted)
	}
	if provider.calls["second post"] != 2 {
		t.Errorf("want 2 attempts on the unreadable post, got %d", provider.calls["second post"])
	}
}

func TestKnownMergesDirectoriesAndIgnoresMissingOnes(t *testing.T) {
	merged, declined := t.TempDir(), t.TempDir()
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(merged, "a.json", `{"replies":[{"platform":"devto","comment_id":"abc","comment":"hi","reply":"thanks"}]}`)
	write(declined, "7.json", `{"replies":[{"platform":"linkedin","comment_id":"urn:li:comment:1","comment":"hi","reply":""}]}`)

	known, err := Known(merged, declined, filepath.Join(merged, "missing"))
	if err != nil {
		t.Fatalf("Known() error = %v", err)
	}
	if len(known) != 2 || !known["devto|abc"] || !known["linkedin|urn:li:comment:1"] {
		t.Fatalf("Known() = %v", known)
	}
	if known, err := Known(); err != nil || len(known) != 0 {
		t.Fatalf("Known() with no directories = %v, %v", known, err)
	}
}

func TestCollectDEVLeavesReaderToReaderReplies(t *testing.T) {
	var tree []devComment
	raw := `[
		{"id_code":"top","body_html":"<p>Question for the author</p>","user":{"username":"ann"},"children":[
			{"id_code":"r2r","body_html":"<p>I think Ann means the cache</p>","user":{"username":"bob"},"children":[
				{"id_code":"r2r2","body_html":"<p>Yes, exactly</p>","user":{"username":"ann"},"children":[]}]},
			{"id_code":"mention","body_html":"<p><a href=\"https://dev.to/neeraj\">@Neeraj</a> did you measure this?</p>","user":{"username":"cat"},"children":[]},
			{"id_code":"othername","body_html":"<p>@neeraj_fan agreed</p>","user":{"username":"dan"},"children":[]}]},
		{"id_code":"mine","body_html":"<p>A note from me</p>","user":{"username":"neeraj"},"children":[
			{"id_code":"tome","body_html":"<p>Reply to the author</p>","user":{"username":"eve"},"children":[
				{"id_code":"aside","body_html":"<p>Eve, see the docs</p>","user":{"username":"bob"},"children":[]}]}]},
		{"id_code":"gone","body_html":"","user":{"username":""},"children":[
			{"id_code":"orphan","body_html":"<p>Reply to a deleted comment</p>","user":{"username":"fay"},"children":[]}]}]`
	if err := json.Unmarshal([]byte(raw), &tree); err != nil {
		t.Fatal(err)
	}
	var got []string
	chains := map[string]string{}
	collectDEV(tree, nil, "neeraj", func(comment devComment, above []devComment) {
		got = append(got, comment.IDCode)
		var chain []string
		for _, earlier := range above {
			chain = append(chain, earlier.IDCode)
		}
		chains[comment.IDCode] = strings.Join(chain, ">")
	})
	want := "top,mention,tome,orphan"
	if strings.Join(got, ",") != want {
		t.Fatalf("pending = %v, want %s", got, want)
	}
	if chains["top"] != "" || chains["mention"] != "top" || chains["tome"] != "mine" || chains["orphan"] != "gone" {
		t.Errorf("chains above the pending comments = %v", chains)
	}
}

func TestPendingLinkedInAnswersTheTopCommentOfAThreadTheAuthorHasNotJoined(t *testing.T) {
	const thread = "urn:li:comment:(urn:li:activity:9,40)"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch strings.TrimSuffix(strings.TrimPrefix(request.URL.Path, "/socialActions/"), "/comments") {
		case post:
			fmt.Fprintf(writer, `{"elements":[{"actor":"urn:li:person:a","commentUrn":%q,"object":"urn:li:activity:9","message":{"text":"Does this hold under load?"},"created":{"time":1},"commentsSummary":{"aggregatedTotalComments":2}}]}`, thread)
		case thread:
			fmt.Fprint(writer, `{"elements":[
				{"actor":"urn:li:person:b","commentUrn":"urn:li:comment:(urn:li:activity:9,41)","message":{"text":"It did for us"},"created":{"time":2}},
				{"actor":"urn:li:person:a","commentUrn":"urn:li:comment:(urn:li:activity:9,42)","message":{"text":"Good to know"},"created":{"time":3}}]}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	client := NewClient(server.Client())
	client.LinkedInBase = server.URL

	pending, err := client.PendingLinkedIn(context.Background(), LinkedInAuth{Token: "t", AuthorURN: me, Version: "202601"}, []Post{{URN: post}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].CommentID != thread || pending[0].Comment != "Does this hold under load?" {
		t.Fatalf("want the top-level comment only, got %+v", pending)
	}
}

func TestThreadStateHoldsRepliesTheThreadHasMovedPast(t *testing.T) {
	const top, first, second = "urn:top", "urn:first", "urn:second"
	reader := func(urn string) linkedInComment { return linkedInComment{Actor: "urn:li:person:a", CommentURN: urn} }
	other := func(urn string) linkedInComment { return linkedInComment{Actor: "urn:li:person:b", CommentURN: urn} }
	mine := linkedInComment{Actor: me, CommentURN: "urn:mine"}
	toTop := Reply{ParentID: top, CommentID: top}
	toFirst := Reply{ParentID: top, CommentID: first}

	for name, test := range map[string]struct {
		children []linkedInComment
		reply    Reply
		want     Outcome
	}{
		"top comment, empty thread":                 {nil, toTop, Posted},
		"top comment, readers replied to it":        {[]linkedInComment{other(first), reader(second)}, toTop, Posted},
		"top comment, author answered since":        {[]linkedInComment{mine}, toTop, AlreadyAnswered},
		"top comment, author joined, reader newer":  {[]linkedInComment{mine, reader(first)}, toTop, Superseded},
		"old file without comment_id":               {[]linkedInComment{other(first)}, Reply{ParentID: top}, Posted},
		"nested comment still newest":               {[]linkedInComment{mine, reader(first)}, toFirst, Posted},
		"nested comment, newer comment by a reader": {[]linkedInComment{mine, reader(first), other(second)}, toFirst, Superseded},
		"nested comment, same reader wrote again":   {[]linkedInComment{mine, reader(first), reader(second)}, toFirst, Superseded},
		"nested comment, author answered since":     {[]linkedInComment{mine, reader(first), mine}, toFirst, AlreadyAnswered},
		"nested comment deleted, author has last":   {[]linkedInComment{mine}, toFirst, AlreadyAnswered},
		"nested comment deleted, thread now empty":  {nil, toFirst, Superseded},
	} {
		if got := threadState(test.children, me, test.reply); got != test.want {
			t.Errorf("%s: got %q, want %q", name, got, test.want)
		}
	}
}

func TestPostLinkedInDoesNotPostASupersededReply(t *testing.T) {
	var created []map[string]any
	server := linkedInServer(t, &created)
	defer server.Close()
	client := NewClient(server.Client())
	client.LinkedInBase = server.URL
	auth := LinkedInAuth{Token: "t", AuthorURN: me, Version: "202601"}

	// Written for a comment that is no longer the newest in its thread.
	stale := Reply{Platform: PlatformLinkedIn, PostID: post, ParentID: top3, CommentID: "urn:li:comment:(urn:li:activity:9,29)", Object: "urn:li:activity:9", Reply: "Late"}
	outcome, err := client.PostLinkedIn(context.Background(), auth, stale)
	if err != nil || outcome != Superseded || len(created) != 0 {
		t.Fatalf("outcome=%q err=%v created=%d, want superseded and nothing posted", outcome, err, len(created))
	}
}
