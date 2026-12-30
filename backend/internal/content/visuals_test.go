package content

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
)

const blogWithDiagrams = `{"title":"Reliable Go Services","slug":"reliable-go-services","description":"A practical guide to reliability patterns for production Go services and the tradeoffs behind them.","tags":["go","backend"],"article_markdown":"# Reliable Go Services\n\nThis article body is intentionally longer than one hundred characters so ParseBundle accepts it.\n\n{{DIAGRAM:request-flow}}\n\nMore prose.\n\n{{DIAGRAM:ghost}}\n\nEnd.","linkedin_post":"Guide {{CANONICAL_URL}}","social_post":"Guide {{CANONICAL_URL}}","diagrams":[{"id":"request-flow","alt":"Request flow","mermaid":"flowchart LR\n A-->B"},{"id":"unplaced","alt":"x","mermaid":"flowchart LR\n A-->B"},{"id":"Bad ID","alt":"x","mermaid":"flowchart LR\n A-->B"}]}`

func TestParseBundleKeepsOnlyPlacedValidDiagrams(t *testing.T) {
	bundle, err := ParseBundle(blogWithDiagrams)
	if err != nil {
		t.Fatalf("ParseBundle() error = %v", err)
	}
	if len(bundle.Diagrams) != 1 || bundle.Diagrams[0].ID != "request-flow" {
		t.Fatalf("diagrams = %#v, want only request-flow", bundle.Diagrams)
	}
	if strings.Contains(bundle.Article, "ghost") || !strings.Contains(bundle.Article, "{{DIAGRAM:request-flow}}") {
		t.Fatalf("placeholders not reconciled: %q", bundle.Article)
	}
}

func TestRenderVisualsEmbedsDiagramsAndCover(t *testing.T) {
	bundle, err := ParseBundle(blogWithDiagrams)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	rendered, warnings, err := RenderVisuals(context.Background(), bundle, RenderOptions{
		RepoRoot: root, ImagesDir: "content/images/2026-01-01", BaseURL: "https://example.com/raw/",
		Diagram: func(_ context.Context, _, output string) error { return os.WriteFile(output, []byte("png"), 0o644) },
	})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("RenderVisuals() error = %v, warnings = %v", err, warnings)
	}
	wantURL := "https://example.com/raw/content/images/2026-01-01/request-flow.png"
	if !strings.Contains(rendered.Article, "![Request flow]("+wantURL+")") || strings.Contains(rendered.Article, "{{DIAGRAM") {
		t.Fatalf("article missing embedded diagram: %q", rendered.Article)
	}
	if rendered.Cover == nil || rendered.Cover.URL != "https://example.com/raw/content/images/2026-01-01/cover.png" {
		t.Fatalf("cover = %#v", rendered.Cover)
	}
	raw, err := os.ReadFile(filepath.Join(root, "content", "images", "2026-01-01", "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil || decoded.Bounds().Dx() != 1500 || decoded.Bounds().Dy() != 630 {
		t.Fatalf("cover is not a 1500x630 PNG: %v", err)
	}
	if images := rendered.LinkedInImages(); len(images) != 1 || images[0].ID != "cover" {
		t.Fatalf("LinkedInImages() = %#v", images)
	}
}

func TestRenderVisualsDropsDiagramThatFailsToRender(t *testing.T) {
	bundle, err := ParseBundle(blogWithDiagrams)
	if err != nil {
		t.Fatal(err)
	}
	rendered, warnings, err := RenderVisuals(context.Background(), bundle, RenderOptions{
		RepoRoot: t.TempDir(), ImagesDir: "content/images/x", BaseURL: "https://example.com",
		Diagram: func(context.Context, string, string) error { return errors.New("parse error") },
	})
	if err != nil {
		t.Fatalf("RenderVisuals() error = %v", err)
	}
	if len(warnings) != 1 || len(rendered.Diagrams) != 0 || strings.Contains(rendered.Article, "{{DIAGRAM") {
		t.Fatalf("failed diagram not dropped cleanly: warnings=%v diagrams=%#v article=%q", warnings, rendered.Diagrams, rendered.Article)
	}
	if rendered.Cover == nil {
		t.Fatal("cover should still be rendered")
	}
}

func TestParseLinkedInBundleKeepsHeadlineAndDropsDiagrams(t *testing.T) {
	raw := `{"title":"Seniority","slug":"seniority","description":"d","tags":["career"],"linkedin_post":"post","social_post":"short","image_headline":"Seniority is judgment, not speed","hashtags":["#softwareengineering","backend","engineering leadership","four"],"diagrams":[{"id":"a","alt":"a","mermaid":"flowchart LR\n A-->B"}]}`
	bundle, err := ParseLinkedInBundle(raw)
	if err != nil {
		t.Fatalf("ParseLinkedInBundle() error = %v", err)
	}
	if bundle.ImageHeadline == "" || len(bundle.Diagrams) != 0 {
		t.Fatalf("bundle = %#v", bundle)
	}
	if got := strings.Join(bundle.LinkedInHashtags(), ","); got != "softwareengineering,backend,EngineeringLeadership" {
		t.Fatalf("LinkedInHashtags() = %q", got)
	}
}

func TestParseBundleKeepsArticleLinkOutOfLinkedInPost(t *testing.T) {
	bundle, err := ParseBundle(blogWithDiagrams)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(bundle.LinkedIn, "CANONICAL_URL") || bundle.LinkedIn != "Guide" {
		t.Fatalf("linkedin post = %q", bundle.LinkedIn)
	}
}

func TestCoverPNGHandlesVeryLongHeadline(t *testing.T) {
	if _, err := CoverPNG(strings.Repeat("Backpressure and overshoot ", 20), "ENGINEERING BLOG", []string{"go", "aws", "sqs", "ecs"}, true); err != nil {
		t.Fatalf("CoverPNG() error = %v", err)
	}
}

func TestCoverPNGKeepsTextInsideTheCentredSafeArea(t *testing.T) {
	raw, err := CoverPNG(strings.Repeat("Wide headline words that must wrap ", 4), "ENGINEERING BLOG", []string{"architecture", "distributed-systems", "go"}, true)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	side := (coverWideWidth - coverSafeWidth) / 2
	for y := 0; y < coverHeight; y++ {
		background := decoded.At(0, y)
		for x := 0; x < coverWideWidth; x++ {
			if x >= side && x < coverWideWidth-side {
				continue
			}
			if decoded.At(x, y) != background {
				t.Fatalf("pixel (%d,%d) outside the safe area is not background", x, y)
			}
		}
	}
}

func TestRenderVisualsKeepsLinkedInOnlyCoverAtLinkPreviewSize(t *testing.T) {
	root := t.TempDir()
	bundle := Bundle{Type: "linkedin", Title: "Seniority", ImageHeadline: "Seniority is judgment, not speed", Tags: []string{"career"}}
	if _, _, err := RenderVisuals(context.Background(), bundle, RenderOptions{RepoRoot: root, ImagesDir: "content/images/x", BaseURL: "https://example.com"}); err != nil {
		t.Fatalf("RenderVisuals() error = %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "content", "images", "x", "cover.png"))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil || decoded.Bounds().Dx() != 1200 || decoded.Bounds().Dy() != 630 {
		t.Fatalf("LinkedIn-only cover is not a 1200x630 PNG: %v", err)
	}
}

func TestCoverPNGIsWideOnlyWhenAsked(t *testing.T) {
	for _, test := range []struct {
		wide  bool
		width int
	}{{true, 1500}, {false, 1200}} {
		raw, err := CoverPNG("A headline", "ENGINEERING NOTES", []string{"go"}, test.wide)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if bounds := decoded.Bounds(); bounds.Dx() != test.width || bounds.Dy() != 630 {
			t.Fatalf("wide=%v cover is %dx%d, want %dx630", test.wide, bounds.Dx(), bounds.Dy(), test.width)
		}
	}
}

func TestTagLineDropsTagsThatDoNotFit(t *testing.T) {
	mono, err := opentype.Parse(gomono.TTF)
	if err != nil {
		t.Fatal(err)
	}
	face, err := newFace(mono, 26)
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()

	tags := []string{"Engineering Culture", "incident management", "postmortems", "ignored"}
	if got, want := tagLine(face, tags, 2000), "#engineeringculture  #incidentmanagement  #postmortems"; got != want {
		t.Fatalf("tagLine() with room = %q, want %q", got, want)
	}
	const room = 480
	got := tagLine(face, tags, room)
	if got != "#engineeringculture" {
		t.Fatalf("tagLine() without room = %q, want the first tag only", got)
	}
	if width := font.MeasureString(face, got).Ceil(); width > room {
		t.Fatalf("tagLine() is %dpx wide, over the %dpx limit", width, room)
	}
	if got := tagLine(face, tags, 50); got != "" {
		t.Fatalf("tagLine() with no room = %q, want empty", got)
	}
}
