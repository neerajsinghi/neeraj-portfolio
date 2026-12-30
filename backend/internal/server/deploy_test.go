package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"neeraj-portfolio/backend/internal/blog"
)

func TestDispatchWorkflowCallsGitHubDispatchEndpoint(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var gotBody map[string]string
	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer testServer.Close()

	dispatchWorkflow(testServer.Client(), testServer.URL, "owner/repo", "frontend.yml", "main", "deploy-secret")

	if gotMethod != http.MethodPost || gotPath != "/repos/owner/repo/actions/workflows/frontend.yml/dispatches" {
		t.Fatalf("request = %s %s, want POST to the workflow dispatches endpoint", gotMethod, gotPath)
	}
	if gotAuth != "Bearer deploy-secret" {
		t.Fatalf("Authorization header = %q, want Bearer deploy-secret", gotAuth)
	}
	if gotBody["ref"] != "main" {
		t.Fatalf("ref = %q, want main", gotBody["ref"])
	}
}

func TestNotifyFrontendDeploySkipsWhenUnconfigured(t *testing.T) {
	t.Setenv("FRONTEND_DEPLOY_TOKEN", "")
	t.Setenv("FRONTEND_DEPLOY_REPO", "")
	notifyFrontendDeploy() // must not panic or call out when unconfigured
}

func TestJustPublished(t *testing.T) {
	now := time.Now().UTC()
	earlier := now.Add(-time.Hour)
	cases := []struct {
		name string
		post blog.Post
		want bool
	}{
		{"published by this write", blog.Post{Status: blog.StatusPublished, PublishedAt: &now, UpdatedAt: now}, true},
		{"edit of a live post", blog.Post{Status: blog.StatusPublished, PublishedAt: &earlier, UpdatedAt: now}, false},
		{"draft", blog.Post{Status: blog.StatusDraft, UpdatedAt: now}, false},
		{"scheduled", blog.Post{Status: blog.StatusScheduled, PublishedAt: &now, UpdatedAt: now}, false},
	}
	for _, testCase := range cases {
		if got := justPublished(testCase.post); got != testCase.want {
			t.Errorf("%s: justPublished = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}
