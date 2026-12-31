package publisher

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"neeraj-portfolio/backend/internal/content"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func TestPublishDEVDefaultsToDraftPayload(t *testing.T) {
	client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		if !strings.Contains(string(body), `"published":false`) {
			t.Fatalf("request body did not create a draft: %s", body)
		}
		return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(`{"id":42,"url":"https://dev.to/example"}`)), Header: make(http.Header)}, nil
	})})

	result, err := client.PublishDEV(context.Background(), content.Bundle{Title: "Title", Article: "Body", Tags: []string{"go"}}, "key", false)
	if err != nil {
		t.Fatalf("PublishDEV() error = %v", err)
	}
	if !result.Draft {
		t.Fatal("PublishDEV() expected a draft result")
	}
}

func TestPublishDEVStripsLeadingTitleAndSendsCover(t *testing.T) {
	cases := []struct {
		name      string
		bundle    content.Bundle
		wantCover string
	}{
		{
			name:      "rendered cover wins",
			bundle:    content.Bundle{Cover: &content.Visual{ID: "cover", URL: "https://example.com/cover.png"}, CanonicalURL: "https://neerajsinghi.com/blogs/post"},
			wantCover: "https://example.com/cover.png",
		},
		{
			name:      "site card is the fallback",
			bundle:    content.Bundle{CanonicalURL: "https://neerajsinghi.com/blogs/post"},
			wantCover: "https://neerajsinghi.com/blogs/post/opengraph-image",
		},
		{name: "no cover off the site", bundle: content.Bundle{CanonicalURL: "https://example.com/post"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var sent struct {
				Article struct {
					Body  string `json:"body_markdown"`
					Cover string `json:"main_image"`
				} `json:"article"`
			}
			client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				body, _ := io.ReadAll(request.Body)
				if err := json.Unmarshal(body, &sent); err != nil {
					t.Fatalf("failed to decode request body: %v", err)
				}
				return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(`{"id":42,"url":"https://dev.to/example"}`)), Header: make(http.Header)}, nil
			})})
			bundle := test.bundle
			bundle.Title, bundle.Tags = "Title", []string{"go"}
			bundle.Article = "# Title\n\nOpening paragraph.\n\n## Section\n\n# not stripped"
			if _, err := client.PublishDEV(context.Background(), bundle, "key", true); err != nil {
				t.Fatalf("PublishDEV() error = %v", err)
			}
			if want := "Opening paragraph.\n\n## Section\n\n# not stripped"; sent.Article.Body != want {
				t.Fatalf("body = %q, want %q", sent.Article.Body, want)
			}
			if sent.Article.Cover != test.wantCover {
				t.Fatalf("main_image = %q, want %q", sent.Article.Cover, test.wantCover)
			}
		})
	}
}

func TestPublishLinkedInEscapesReservedCharacters(t *testing.T) {
	var sentPayload struct {
		Commentary string `json:"commentary"`
	}
	client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		if err := json.Unmarshal(body, &sentPayload); err != nil {
			t.Fatalf("failed to decode request body: %v", err)
		}
		header := make(http.Header)
		header.Set("x-restli-id", "urn:li:share:123")
		return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(`{}`)), Header: header}, nil
	})})

	bundle := content.Bundle{LinkedIn: `design (warm-state) #tips @[test]`}
	if _, err := client.PublishLinkedIn(context.Background(), bundle, "token", "urn:li:person:1", "202607"); err != nil {
		t.Fatalf("PublishLinkedIn() error = %v", err)
	}
	if want := `design \(warm-state\) \#tips \@\[test\]`; sentPayload.Commentary != want {
		t.Fatalf("commentary escaping mismatch: got %q, want %q", sentPayload.Commentary, want)
	}
}

func linkedInImageBundle() content.Bundle {
	return content.Bundle{
		LinkedIn: "post",
		Cover:    &content.Visual{ID: "cover", Alt: "Cover", URL: "https://images.example/cover.png"},
		Diagrams: []content.Visual{{ID: "flow", Alt: "Flow", URL: "https://images.example/flow.png"}},
	}
}

func TestPublishLinkedInAttachesOnlyTheCover(t *testing.T) {
	var postBody string
	uploads := 0
	client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		respond := func(status int, body string) (*http.Response, error) {
			header := make(http.Header)
			header.Set("x-restli-id", "urn:li:share:9")
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: header}, nil
		}
		switch {
		case request.URL.Host == "images.example":
			return respond(http.StatusOK, "png-bytes")
		case strings.HasPrefix(request.URL.Path, "/rest/images"):
			return respond(http.StatusOK, `{"value":{"uploadUrl":"https://upload.example/put","image":"urn:li:image:1"}}`)
		case request.URL.Host == "upload.example":
			uploads++
			if request.Method != http.MethodPut || request.Header.Get("Authorization") != "Bearer token" {
				t.Fatalf("unexpected upload request: %s %v", request.Method, request.Header)
			}
			return respond(http.StatusCreated, "")
		default:
			body, _ := io.ReadAll(request.Body)
			postBody = string(body)
			return respond(http.StatusCreated, `{}`)
		}
	})})

	result, err := client.PublishLinkedIn(context.Background(), linkedInImageBundle(), "token", "urn:li:person:1", "202607")
	if err != nil {
		t.Fatalf("PublishLinkedIn() error = %v", err)
	}
	if uploads != 1 || result.Images != 1 || result.Warning != "" {
		t.Fatalf("uploads = %d, result = %#v", uploads, result)
	}
	if !strings.Contains(postBody, `"media":{"altText":"Cover","id":"urn:li:image:1"}`) || strings.Contains(postBody, "multiImage") {
		t.Fatalf("post body should carry exactly the cover: %s", postBody)
	}
}

// linkedInAPI fakes LinkedIn for text posts and records what was sent.
type linkedInAPI struct {
	t             *testing.T
	commentStatus int
	post, comment string
	update        string
}

func (api *linkedInAPI) client() *Client {
	return NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(request.Body)
		var body struct {
			Commentary string `json:"commentary"`
			Message    struct {
				Text string `json:"text"`
			} `json:"message"`
			Patch struct {
				Set struct {
					Commentary string `json:"commentary"`
				} `json:"$set"`
			} `json:"patch"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			api.t.Fatalf("decode %s: %v", request.URL, err)
		}
		header := make(http.Header)
		header.Set("x-restli-id", "urn:li:share:9")
		status := http.StatusCreated
		switch {
		case strings.HasSuffix(request.URL.Path, "/comments"):
			if !strings.Contains(request.URL.EscapedPath(), "urn%3Ali%3Ashare%3A9") {
				api.t.Fatalf("comment URL does not encode the post URN: %s", request.URL.EscapedPath())
			}
			api.comment = body.Message.Text
			status = api.commentStatus
		case request.Header.Get("X-RestLi-Method") == "PARTIAL_UPDATE":
			api.update = body.Patch.Set.Commentary
			status = http.StatusNoContent
		default:
			api.post = body.Commentary
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{}`)), Header: header}, nil
	})})
}

func TestPublishLinkedInStripsMarkdownAndAddsHashtags(t *testing.T) {
	api := &linkedInAPI{t: t, commentStatus: http.StatusCreated}
	bundle := content.Bundle{
		Type:     "linkedin",
		LinkedIn: "Hook line.\n\n**They stop waiting.** Use `kid` rotation.\n\n- first\n- second",
		Tags:     []string{"career growth", "Go", "backend engineering", "extra"},
	}
	if _, err := api.client().PublishLinkedIn(context.Background(), bundle, "token", "urn:li:person:1", "202607"); err != nil {
		t.Fatalf("PublishLinkedIn() error = %v", err)
	}
	want := "Hook line.\n\nThey stop waiting. Use kid rotation.\n\n• first\n• second\n\n{hashtag|\\#|CareerGrowth} {hashtag|\\#|golang} {hashtag|\\#|BackendEngineering}"
	if api.post != want {
		t.Fatalf("commentary mismatch:\n got %q\nwant %q", api.post, want)
	}
	if api.comment != "" {
		t.Fatalf("a LinkedIn-only post must not get a link comment: %q", api.comment)
	}
}

func TestPlainLinkedInTextNumbersBoldLeadIns(t *testing.T) {
	for _, test := range []struct{ name, in, want string }{
		{"list of points",
			"Hook line.\n\n**First point.** Body one.\n\n**Second point:** body two.\n\nClosing line.",
			"Hook line.\n\n1. First point.\nBody one.\n\n2. Second point:\nbody two.\n\nClosing line."},
		{"label on its own line",
			"**First point**\nBody one.\n\n__Second point__\n\nBody two.",
			"1. First point\nBody one.\n\n2. Second point\n\nBody two."},
		{"single label is only unbolded", "Hook.\n\n**Only point.** Body.", "Hook.\n\nOnly point. Body."},
		{"bold inside a sentence is only unbolded", "This **matters** a lot.\n\nSo does **this** one.", "This matters a lot.\n\nSo does this one."},
		{"bold with more bold later in the line",
			"**One.** Uses **a** thing.\n\n**Two.** Plain.",
			"1. One.\nUses a thing.\n\n2. Two.\nPlain."},
	} {
		if got := plainLinkedInText(test.in); got != test.want {
			t.Errorf("%s:\n got %q\nwant %q", test.name, got, test.want)
		}
	}
}

func TestPlainLinkedInTextRemovesMarkdown(t *testing.T) {
	for _, test := range []struct{ name, in, want string }{
		{"bold", "**Bold lead.** Rest.", "Bold lead. Rest."},
		{"italic", "An *italic* word and a _second_ one.", "An italic word and a second one."},
		{"adjacent italics", "*one* *two* _three_ _four_", "one two three four"},
		{"bold italic", "***both*** done", "both done"},
		{"strikethrough", "~~old~~ new", "old new"},
		{"quote", "> a quoted line\n> second", "a quoted line\nsecond"},
		{"image", "Before.\n\n![diagram](https://example.com/a.png)\n\nAfter.", "Before.\n\nAfter."},
		{"link", "See [the docs](https://example.com/docs).", "See the docs https://example.com/docs."},
		{"heading and rule", "## Title\n\n---\n\nBody", "Title\n\nBody"},
		{"bullets", "- dash\n* star\n  - nested\n1. numbered", "• dash\n• star\n• nested\n1. numbered"},
		{"code", "Use `ctx.Done()`:\n```go\nx := 1\n```\nDone.", "Use ctx.Done():\nx := 1\nDone."},
		{"symbols that are not Markdown", "snake_case_name, 2 * 3 * 4, a_b and x*y stay; 5 > 3.", "snake_case_name, 2 * 3 * 4, a_b and x*y stay; 5 > 3."},
		{"plain text", "Hook line.\n\nSecond paragraph.", "Hook line.\n\nSecond paragraph."},
	} {
		if got := plainLinkedInText(test.in); got != test.want {
			t.Errorf("%s:\n got %q\nwant %q", test.name, got, test.want)
		}
	}
}

func blogLinkBundle() content.Bundle {
	return content.Bundle{
		Type: "blog", CanonicalURL: "https://neerajsinghi.com/blogs/x", Hashtags: []string{"golang"},
		LinkedIn: "Claim.\n\nFull write-up in the comments.\n\nhttps://neerajsinghi.com/blogs/x",
	}
}

func TestPublishLinkedInPutsArticleLinkInFirstComment(t *testing.T) {
	api := &linkedInAPI{t: t, commentStatus: http.StatusCreated}
	result, err := api.client().PublishLinkedIn(context.Background(), blogLinkBundle(), "token", "urn:li:person:1", "202607")
	if err != nil {
		t.Fatalf("PublishLinkedIn() error = %v", err)
	}
	if strings.Contains(api.post, "neerajsinghi.com") || !strings.HasSuffix(api.post, `{hashtag|\#|golang}`) {
		t.Fatalf("post body should carry no link and end with hashtags: %q", api.post)
	}
	if api.comment != "Full write-up: https://neerajsinghi.com/blogs/x" || api.update != "" || result.Warning != "" {
		t.Fatalf("comment = %q, update = %q, warning = %q", api.comment, api.update, result.Warning)
	}
}

func TestPublishLinkedInEditsLinkIntoPostWhenCommentIsRefused(t *testing.T) {
	api := &linkedInAPI{t: t, commentStatus: http.StatusForbidden}
	result, err := api.client().PublishLinkedIn(context.Background(), blogLinkBundle(), "token", "urn:li:person:1", "202607")
	if err != nil {
		t.Fatalf("PublishLinkedIn() error = %v", err)
	}
	// The line sending readers to the comments is replaced, not kept above a
	// link that is no longer in the comments.
	want := "Claim.\n\nFull write-up:\nhttps://neerajsinghi.com/blogs/x\n\n{hashtag|\\#|golang}"
	if api.update != want {
		t.Fatalf("fallback edit mismatch:\n got %q\nwant %q", api.update, want)
	}
	if !strings.Contains(result.Warning, "placed in the post body") {
		t.Fatalf("warning = %q", result.Warning)
	}
}

func TestTextWithLinkOnlyDropsAClosingCommentsPointer(t *testing.T) {
	for text, want := range map[string]string{
		"Claim.\n\nFull write-up in the comments.":           "Claim.\n\nFull write-up:\nL",
		"Claim.\n\nLink in the first comment":                "Claim.\n\nFull write-up:\nL",
		"Argue it out in the comments.\n\nThe fix is small.": "Argue it out in the comments.\n\nThe fix is small.\n\nFull write-up:\nL",
		"Claim.":                         "Claim.\n\nFull write-up:\nL",
		"Full write-up in the comments.": "Full write-up:\nL",
	} {
		if got := textWithLink(text, "L"); got != want {
			t.Errorf("textWithLink(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestPublishLinkedInFallsBackToTextWhenImagesFail(t *testing.T) {
	posts := 0
	client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		header := make(http.Header)
		header.Set("x-restli-id", "urn:li:share:9")
		if request.URL.Host == "images.example" {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Header: header}, nil
		}
		posts++
		body, _ := io.ReadAll(request.Body)
		if strings.Contains(string(body), `"content"`) {
			t.Fatalf("text fallback still carried media: %s", body)
		}
		return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(`{}`)), Header: header}, nil
	})})

	result, err := client.PublishLinkedIn(context.Background(), linkedInImageBundle(), "token", "urn:li:person:1", "202607")
	if err != nil {
		t.Fatalf("PublishLinkedIn() error = %v", err)
	}
	if posts != 1 || result.Images != 0 || result.Warning == "" {
		t.Fatalf("posts = %d, result = %#v", posts, result)
	}
}

func TestPublishDEVSendsCoverAsMainImage(t *testing.T) {
	client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		if !strings.Contains(string(body), `"main_image":"https://images.example/cover.png"`) {
			t.Fatalf("request body missing main_image: %s", body)
		}
		return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(`{"id":42,"url":"https://dev.to/example"}`)), Header: make(http.Header)}, nil
	})})
	bundle := linkedInImageBundle()
	bundle.Type, bundle.Article, bundle.Tags = "blog", "Body", []string{"go"}
	if _, err := client.PublishDEV(context.Background(), bundle, "key", false); err != nil {
		t.Fatalf("PublishDEV() error = %v", err)
	}
}

func TestPublishDEVSendsOnlyFollowedTags(t *testing.T) {
	client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		if !strings.Contains(string(body), `"tags":"go,distributedsystems,backend"`) {
			t.Fatalf("request body tags were not normalized: %s", body)
		}
		return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(`{"id":42,"url":"https://dev.to/example"}`)), Header: make(http.Header)}, nil
	})})
	bundle := content.Bundle{Title: "Title", Article: "Body", Tags: []string{"Go", "distributed-systems", "backend", "made up tag"}}
	if _, err := client.PublishDEV(context.Background(), bundle, "key", true); err != nil {
		t.Fatalf("PublishDEV() error = %v", err)
	}
}

func TestPublishDEVSkipsCareerAndLinkedInPosts(t *testing.T) {
	client := NewClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("PublishDEV() called DEV for a post that must be skipped")
		return nil, nil
	})})
	for name, bundle := range map[string]content.Bundle{
		"career":   {Title: "Title", Article: "Body", Tags: []string{"backend", "hiring", "go"}},
		"untagged": {Title: "Title", Article: "Body", Tags: []string{"engineering philosophy", "backend"}},
		"linkedin": {Title: "Title", Type: "linkedin", Tags: []string{"go"}},
	} {
		if _, err := client.PublishDEV(context.Background(), bundle, "key", true); !errors.Is(err, ErrDEVSkipped) {
			t.Fatalf("%s: PublishDEV() error = %v, want ErrDEVSkipped", name, err)
		}
	}
}

func TestPublishDEVSendsAIDisclosure(t *testing.T) {
	for name, test := range map[string]struct {
		level, recorded, wantSent, wantWarning string
	}{
		"generated":    {level: "fully_autonomous", recorded: "fully_autonomous", wantSent: `"ai_disclosure_level":"fully_autonomous"`},
		"assisted":     {level: " Some_AI ", recorded: "some_ai", wantSent: `"ai_disclosure_level":"some_ai"`},
		"not stated":   {level: "", recorded: "not_disclosed"},
		"not recorded": {level: "some_ai", recorded: "not_disclosed", wantSent: `"ai_disclosure_level":"some_ai"`, wantWarning: "set it on the article by hand"},
	} {
		t.Run(name, func(t *testing.T) {
			client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				body, _ := io.ReadAll(request.Body)
				if test.wantSent == "" && strings.Contains(string(body), "ai_disclosure_level") {
					t.Fatalf("request body states a disclosure the bundle did not: %s", body)
				}
				if !strings.Contains(string(body), test.wantSent) {
					t.Fatalf("request body missing %s: %s", test.wantSent, body)
				}
				reply := `{"id":42,"url":"https://dev.to/example","ai_disclosure_level":"` + test.recorded + `"}`
				return &http.Response{StatusCode: http.StatusCreated, Body: io.NopCloser(strings.NewReader(reply)), Header: make(http.Header)}, nil
			})})
			bundle := content.Bundle{Title: "Title", Article: "Body", Tags: []string{"go"}, AIDisclosure: test.level}
			result, err := client.PublishDEV(context.Background(), bundle, "key", true)
			if err != nil {
				t.Fatalf("PublishDEV() error = %v", err)
			}
			if (test.wantWarning == "") != (result.Warning == "") || !strings.Contains(result.Warning, test.wantWarning) {
				t.Fatalf("warning = %q, want it to contain %q", result.Warning, test.wantWarning)
			}
		})
	}
}

func TestPublishDEVRejectsUnknownAIDisclosure(t *testing.T) {
	client := NewClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("PublishDEV() called DEV with an invalid disclosure")
		return nil, nil
	})})
	bundle := content.Bundle{Title: "Title", Article: "Body", Tags: []string{"go"}, AIDisclosure: "mostly human"}
	if _, err := client.PublishDEV(context.Background(), bundle, "key", true); err == nil {
		t.Fatal("PublishDEV() expected an error for an unknown ai_disclosure")
	}
}
