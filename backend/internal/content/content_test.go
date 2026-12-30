package content

import (
	"strings"
	"testing"
)

func TestParseBundleAcceptsFencedJSON(t *testing.T) {
	raw := "```json\n{\"title\":\"Reliable Go Services\",\"slug\":\"reliable-go-services\",\"description\":\"A practical guide to reliability patterns for production Go services and the tradeoffs behind them.\",\"tags\":[\"go\",\"backend\"],\"article_markdown\":\"# Reliable Go Services\\n\\nThis article body is intentionally longer than one hundred characters so ParseBundle accepts it during validation tests.\",\"linkedin_post\":\"A practical reliability guide {{CANONICAL_URL}}\",\"social_post\":\"Reliable Go services: {{CANONICAL_URL}}\"}\n```"

	bundle, err := ParseBundle(raw)
	if err != nil {
		t.Fatalf("ParseBundle() error = %v", err)
	}
	if bundle.Slug != "reliable-go-services" {
		t.Fatalf("ParseBundle() slug = %q", bundle.Slug)
	}
	if strings.HasPrefix(bundle.Article, "#") {
		t.Fatalf("ParseBundle() kept the duplicate title heading: %q", bundle.Article)
	}
}

func TestParseBundleRejectsIncompleteBundle(t *testing.T) {
	if _, err := ParseBundle(`{"title":"Incomplete"}`); err == nil {
		t.Fatal("ParseBundle() expected an error")
	}
}

func TestParseBundleRejectsTooLongTitle(t *testing.T) {
	raw := `{"title":"Kubernetes Readiness Gates as Release Safety Primitives: Traffic Admission, Rollout Sequencing, and the Premature-Ready Failure Mode","slug":"readiness-gates-release-safety","description":"A practical deep dive into rollout sequencing and readiness gates for production Kubernetes workloads.","tags":["kubernetes"],"article_markdown":"This article body is intentionally longer than one hundred characters so ParseBundle catches title-length violations before import jobs fail.","linkedin_post":"LinkedIn copy {{CANONICAL_URL}}","social_post":"Social copy {{CANONICAL_URL}}"}`
	if _, err := ParseBundle(raw); err == nil {
		t.Fatal("ParseBundle() expected an error for title longer than 120 characters")
	}
}

func TestParseBundleAcceptsUnicodeTitleAtCharacterLimit(t *testing.T) {
	title := strings.Repeat("界", 120)
	raw := `{"title":"` + title + `","slug":"unicode-title-limit","description":"A practical deep dive into rollout sequencing and readiness gates for production Kubernetes workloads.","tags":["kubernetes"],"article_markdown":"This article body is intentionally longer than one hundred characters so ParseBundle catches title-length violations before import jobs fail.","linkedin_post":"LinkedIn copy {{CANONICAL_URL}}","social_post":"Social copy {{CANONICAL_URL}}"}`
	if _, err := ParseBundle(raw); err != nil {
		t.Fatalf("ParseBundle() error = %v", err)
	}
}

func TestParseBundleRejectsUnicodeTitlePastCharacterLimit(t *testing.T) {
	title := strings.Repeat("界", 121)
	raw := `{"title":"` + title + `","slug":"unicode-title-over-limit","description":"A practical deep dive into rollout sequencing and readiness gates for production Kubernetes workloads.","tags":["kubernetes"],"article_markdown":"This article body is intentionally longer than one hundred characters so ParseBundle catches title-length violations before import jobs fail.","linkedin_post":"LinkedIn copy {{CANONICAL_URL}}","social_post":"Social copy {{CANONICAL_URL}}"}`
	if _, err := ParseBundle(raw); err == nil {
		t.Fatal("ParseBundle() expected an error for Unicode title longer than 120 characters")
	}
}
func TestParseBundleKeepsOnlyFollowedTags(t *testing.T) {
	raw := `{"title":"Why our ECS workers scaled to 40 tasks","slug":"ecs-overshoot","description":"A practical deep dive into rollout sequencing and readiness gates for production Kubernetes workloads.","tags":["Go","distributed-systems","zero trust thing","performance"],"article_markdown":"This article body is intentionally longer than one hundred characters so ParseBundle accepts it during validation tests.","linkedin_post":"LinkedIn copy {{CANONICAL_URL}}","social_post":"Social copy {{CANONICAL_URL}}"}`
	bundle, err := ParseBundle(raw)
	if err != nil {
		t.Fatalf("ParseBundle() error = %v", err)
	}
	if got := strings.Join(bundle.Tags, ","); got != "go,distributedsystems,performance" {
		t.Fatalf("ParseBundle() tags = %q", got)
	}
}

func TestParseBundleRejectsArticleWithoutTopicTag(t *testing.T) {
	raw := `{"title":"Mentoring as engineering leverage","slug":"mentoring","description":"A practical deep dive into rollout sequencing and readiness gates for production Kubernetes workloads.","tags":["career growth","backend"],"article_markdown":"This article body is intentionally longer than one hundred characters so ParseBundle accepts it during validation tests.","linkedin_post":"LinkedIn copy {{CANONICAL_URL}}","social_post":"Social copy {{CANONICAL_URL}}"}`
	if _, err := ParseBundle(raw); err == nil {
		t.Fatal("ParseBundle() expected an error for an article with no topic tag")
	}
}

func TestDEVTagsKeepsOneBroadTagAndFourAtMost(t *testing.T) {
	got := strings.Join(DEVTags([]string{"backend", "golang", "k8s", "architecture", "redis", "aws", "kafka"}), ",")
	if got != "go,kubernetes,redis,backend" {
		t.Fatalf("DEVTags() = %q", got)
	}
}

func TestFindRepeat(t *testing.T) {
	earlier := []Bundle{
		{Type: "blog", Title: "ECS Task Scaling Under SQS Backpressure: Queue Depth Arithmetic, Target Tracking Limits, and the Overshoot Problem"},
		{Type: "linkedin", Title: "Code Review Culture as Engineering Signal"},
	}
	repeat := Bundle{Type: "blog", Title: "Why ECS overshoots when scaling on SQS queue depth", Slug: "ecs-sqs-scaling-overshoot"}
	if match, ok := FindRepeat(repeat, earlier); !ok || match.Title != earlier[0].Title {
		t.Fatalf("FindRepeat() = %q, %v; want the ECS article", match.Title, ok)
	}
	fresh := Bundle{Type: "blog", Title: "How big a map before sync.Map pays off", Slug: "sync-map-crossover"}
	if match, ok := FindRepeat(fresh, earlier); ok {
		t.Fatalf("FindRepeat() flagged a new topic as a repeat of %q", match.Title)
	}
	// A LinkedIn post and an article may share a subject.
	crossType := Bundle{Type: "blog", Title: "Code Review Culture as Engineering Signal"}
	if _, ok := FindRepeat(crossType, earlier); ok {
		t.Fatal("FindRepeat() compared bundles of different types")
	}
}

func TestParseBundleSetsDefaultAIDisclosure(t *testing.T) {
	// The model may not grade its own work: whatever it returns, a freshly
	// generated article gets the pipeline's default disclosure.
	raw := `{"title":"Why our ECS workers scaled to 40 tasks","slug":"ecs-overshoot","description":"A practical deep dive into rollout sequencing and readiness gates for production Kubernetes workloads.","tags":["go","aws"],"ai_disclosure":"no_ai","article_markdown":"This article body is intentionally longer than one hundred characters so ParseBundle accepts it during validation tests.","linkedin_post":"LinkedIn copy","social_post":"Social copy {{CANONICAL_URL}}"}`
	bundle, err := ParseBundle(raw)
	if err != nil {
		t.Fatalf("ParseBundle() error = %v", err)
	}
	if bundle.AIDisclosure != "some_ai" {
		t.Fatalf("ParseBundle() ai_disclosure = %q, want %q", bundle.AIDisclosure, "some_ai")
	}
}
