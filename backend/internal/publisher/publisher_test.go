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

func TestPublishLinkedInUploadsImagesAndAttachesThem(t *testing.T) {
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
	if uploads != 2 || result.Images != 2 || result.Warning != "" {
		t.Fatalf("uploads = %d, result = %#v", uploads, result)
	}
	if !strings.Contains(postBody, `"multiImage"`) || !strings.Contains(postBody, `"altText":"Cover"`) {
		t.Fatalf("post body missing images: %s", postBody)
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
