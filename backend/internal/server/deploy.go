package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"neeraj-portfolio/backend/internal/blog"
)

const githubAPIBaseURL = "https://api.github.com"

var deployHTTPClient = &http.Client{Timeout: 5 * time.Second}

// justPublished reports whether the write that produced post is the one that
// took it live. The store stamps PublishedAt and UpdatedAt with the same
// instant on that write only; later edits to a live post keep the original
// PublishedAt, so they revalidate without rebuilding the whole site.
func justPublished(post blog.Post) bool {
	return post.Status == blog.StatusPublished && post.PublishedAt != nil && post.PublishedAt.Equal(post.UpdatedAt)
}

// notifyFrontendDeploy reruns the frontend build-and-deploy workflow after a
// post goes live from the admin console or the scheduled publisher, so every
// statically built page includes it. (The content-import workflow dispatches
// the same workflow itself for pipeline publishes.) Best effort like
// notifyFrontendRevalidate: never fails the caller. Skipped unless both
// FRONTEND_DEPLOY_TOKEN (a GitHub token with Actions write on the repository)
// and FRONTEND_DEPLOY_REPO ("owner/name") are set.
func notifyFrontendDeploy() {
	token := os.Getenv("FRONTEND_DEPLOY_TOKEN")
	repo := os.Getenv("FRONTEND_DEPLOY_REPO")
	if token == "" || repo == "" {
		return
	}
	workflow := os.Getenv("FRONTEND_DEPLOY_WORKFLOW")
	if workflow == "" {
		workflow = "frontend.yml"
	}
	ref := os.Getenv("FRONTEND_DEPLOY_REF")
	if ref == "" {
		ref = "main"
	}
	dispatchWorkflow(deployHTTPClient, githubAPIBaseURL, repo, workflow, ref, token)
}

func dispatchWorkflow(client *http.Client, baseURL, repo, workflow, ref, token string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"ref": ref})
	url := baseURL + "/repos/" + repo + "/actions/workflows/" + workflow + "/dispatches"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		log.Printf("frontend deploy: build request failed: %v", err)
		return
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		log.Printf("frontend deploy: request failed: %v", err)
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		log.Printf("frontend deploy: unexpected status %d", response.StatusCode)
	}
}
