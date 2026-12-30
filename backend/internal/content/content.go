package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"neeraj-portfolio/backend/internal/llm"
)

type Bundle struct {
	Title        string   `json:"title"`
	Slug         string   `json:"slug"`
	Description  string   `json:"description"`
	CanonicalURL string   `json:"canonical_url,omitempty"`
	Tags         []string `json:"tags"`
	Article      string   `json:"article_markdown"`
	LinkedIn     string   `json:"linkedin_post"`
	Social       string   `json:"social_post"`
	CreatedAt    string   `json:"created_at"`
	// Type distinguishes a full blog bundle ("blog", the default) from a
	// "linkedin" bundle that has no article and must never be published to DEV.
	Type string `json:"type,omitempty"`
	// ImageHeadline is the short line drawn on a LinkedIn-only bundle's cover card.
	ImageHeadline string `json:"image_headline,omitempty"`
	// Cover is the generated title card. Diagrams start as Mermaid source from
	// the model; `content render` turns both into PNG files with public URLs.
	Cover    *Visual  `json:"cover,omitempty"`
	Diagrams []Visual `json:"diagrams,omitempty"`
}

// Visual is one image attached to a bundle. Path is repository-relative and
// URL is where the same file is publicly reachable once the bundle is merged.
type Visual struct {
	ID      string `json:"id"`
	Alt     string `json:"alt"`
	Mermaid string `json:"mermaid,omitempty"`
	Path    string `json:"path,omitempty"`
	URL     string `json:"url,omitempty"`
}

const (
	maxBlogDiagrams     = 2
	maxLinkedInDiagrams = 1
	maxMermaidLength    = 4000
)

var (
	visualIDPattern    = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	blankRuns          = regexp.MustCompile(`\n{3,}`)
	diagramPlaceholder = regexp.MustCompile(`[ \t]*\{\{DIAGRAM:([^}]*)\}\}[ \t]*`)
)

// LinkedInImages lists the rendered images to attach to the LinkedIn post:
// the cover card first, then any diagrams.
func (bundle Bundle) LinkedInImages() []Visual {
	images := make([]Visual, 0, 1+len(bundle.Diagrams))
	if bundle.Cover != nil && bundle.Cover.Rendered() {
		images = append(images, *bundle.Cover)
	}
	for _, diagram := range bundle.Diagrams {
		if diagram.Rendered() {
			images = append(images, diagram)
		}
	}
	return images
}

// Rendered reports whether the visual has been turned into an image file.
func (visual Visual) Rendered() bool {
	return visual.Path != "" || visual.URL != ""
}

// DiagramPlaceholder is the token the model leaves in the article where a
// diagram belongs; rendering swaps it for a Markdown image.
func DiagramPlaceholder(id string) string {
	return "{{DIAGRAM:" + id + "}}"
}

// StripLeadingTitle drops a level-one heading that opens the article. The
// site and DEV both render the bundle title themselves, so a leading "# Title"
// shows the title twice and repeats it in search snippets.
func StripLeadingTitle(article string) string {
	trimmed := strings.TrimLeft(article, " \t\r\n")
	if !strings.HasPrefix(trimmed, "# ") {
		return article
	}
	if newline := strings.IndexByte(trimmed, '\n'); newline >= 0 {
		return strings.TrimLeft(trimmed[newline+1:], " \t\r\n")
	}
	return ""
}

// StripDiagramPlaceholders removes placeholders that have no matching diagram
// so an unrendered token never reaches a published article.
func StripDiagramPlaceholders(article string, keep map[string]bool) string {
	stripped := diagramPlaceholder.ReplaceAllStringFunc(article, func(match string) string {
		id := strings.TrimSpace(diagramPlaceholder.FindStringSubmatch(match)[1])
		if keep[id] {
			return match
		}
		return ""
	})
	return blankRuns.ReplaceAllString(stripped, "\n\n")
}

// cleanDiagrams keeps well-formed diagrams only. A bad diagram is dropped
// rather than failing the whole bundle: the prose is the deliverable.
func cleanDiagrams(diagrams []Visual, limit int) []Visual {
	cleaned := make([]Visual, 0, len(diagrams))
	seen := make(map[string]bool, len(diagrams))
	for _, diagram := range diagrams {
		id := strings.TrimSpace(strings.ToLower(diagram.ID))
		source := strings.TrimSpace(diagram.Mermaid)
		if len(cleaned) == limit || !visualIDPattern.MatchString(id) || id == "cover" || seen[id] || source == "" || len(source) > maxMermaidLength {
			continue
		}
		seen[id] = true
		cleaned = append(cleaned, Visual{ID: id, Alt: strings.TrimSpace(diagram.Alt), Mermaid: source})
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

type Generator struct {
	provider llm.Provider
}

func NewGenerator(provider llm.Provider) *Generator {
	return &Generator{provider: provider}
}

func (g *Generator) Generate(ctx context.Context, topic, audience, canonicalBase string) (Bundle, error) {
	if strings.TrimSpace(topic) == "" {
		return Bundle{}, errors.New("topic is required")
	}
	if audience == "" {
		audience = "senior backend, cloud, and AI engineers"
	}

	prompt := fmt.Sprintf(`Create an original, technically rigorous article about %q for %s.
Neeraj's editorial authority comes from 10+ years building production Go backends, microservices, SDKs, distributed systems, security controls, data-intensive services, and AWS delivery systems. Keep the article aligned with that background without inventing personal anecdotes or claiming he implemented the specific example.

Editorial requirements:
- Make backend engineering the center of the article. Prefer Go examples and internals where they clarify the design.
- Explain production mechanics, failure modes, operational consequences, and design tradeoffs instead of giving a generic overview.
- Favor system design, Go internals and language concepts, concurrency, networking, storage, caching, reliability, security, observability, APIs, distributed systems, and modern backend infrastructure.
- Cover AI only when the main problem is backend architecture, retrieval, tool execution, data flow, reliability, evaluation, security, or cost control.
- Avoid frontend tutorials, beginner syntax walkthroughs, career advice, vague trend summaries, and listicles about tools.
- Include at least one concrete architecture, request flow, algorithm, or coherent Go example and close with a practical decision framework.
- Title: at most 70 characters, one concrete promise a reader would search for or click, such as a question, a "why"/"how" statement, or a named failure. Never use the shape "Topic: A, B, and the C Problem", never a colon followed by a list, and do not end with "Problem", "Trap", "Boundary", or "Tradeoff".
- Tags: lowercase letters and digits only. Use "go" when the article contains Go code, then the specific technologies or topics a reader follows (for example kafka, redis, postgres, kubernetes, aws, grpc, security, observability, distributedsystems, llm). Use at most one broad tag from backend, architecture, performance, programming.
- Do not repeat the title as a heading: article_markdown starts with the opening paragraph and uses ## for sections.
- End article_markdown with one short, specific question to the reader about how they handle the article's central tradeoff in production, as its own final paragraph after the decision framework. It must be answerable from experience, not "What do you think?".
- Include 1 or 2 diagrams that carry real information: an architecture, request flow, state machine, or sequence the prose depends on. Write each as Mermaid source in "diagrams" and put its placeholder {{DIAGRAM:<id>}} alone on its own line in article_markdown where the diagram belongs, after the paragraph that introduces it.
- Mermaid rules: use only flowchart TD, sequenceDiagram, or stateDiagram-v2 (top-to-bottom, never a wide left-to-right strip); at most 12 nodes; short labels; wrap any label containing punctuation in double quotes; no HTML, styling, click handlers, or comments.

Return only one JSON object matching this shape:
{"title":"...","slug":"lowercase-hyphenated","description":"120-160 characters","tags":["up-to-4"],"article_markdown":"1200-1800 word markdown article","linkedin_post":"professional post under 2500 characters with the article URL placeholder {{CANONICAL_URL}}","social_post":"post under 280 characters with {{CANONICAL_URL}}","diagrams":[{"id":"lowercase-hyphenated","alt":"one sentence describing what the diagram shows","mermaid":"mermaid source"}]}
Use concrete examples and practical tradeoffs. Do not invent personal experiences, employers, benchmarks, quotations, or sources. Do not wrap the JSON in Markdown.`, topic, audience)

	response, err := g.provider.Complete(ctx, llm.Request{
		System:    "You are Neeraj Singhi's senior backend technical editor. Write precise, production-oriented engineering prose without hype, filler, beginner-level padding, or fabricated claims.",
		Messages:  []llm.Message{{Role: "user", Content: prompt}},
		MaxTokens: 8000,
	})
	if err != nil {
		return Bundle{}, err
	}

	raw := responseText(response)
	bundle, err := ParseBundle(raw)
	if err != nil {
		return Bundle{}, err
	}
	bundle.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	if canonicalBase != "" {
		bundle.CanonicalURL = strings.TrimRight(canonicalBase, "/") + "/blog/" + bundle.Slug
		bundle.LinkedIn = strings.ReplaceAll(bundle.LinkedIn, "{{CANONICAL_URL}}", bundle.CanonicalURL)
		bundle.Social = strings.ReplaceAll(bundle.Social, "{{CANONICAL_URL}}", bundle.CanonicalURL)
	}
	return bundle, nil
}

// GenerateLinkedInOnly creates a short LinkedIn-only bundle with no article,
// for alternate-day posts that are never published as a blog.
func (g *Generator) GenerateLinkedInOnly(ctx context.Context, topic, audience string) (Bundle, error) {
	if strings.TrimSpace(topic) == "" {
		return Bundle{}, errors.New("topic is required")
	}
	if audience == "" {
		audience = "senior backend, cloud, and AI engineers"
	}

	prompt := fmt.Sprintf(`Write an original, professional LinkedIn post about %q for %s.
Neeraj's voice comes from 10+ years building production Go backends, microservices, SDKs, distributed systems, security controls, data-intensive services, and AWS delivery systems. Keep opinions and framing consistent with that background without inventing specific personal anecdotes, employers, or metrics.

Requirements:
- This is not a blog article. Do not write article prose, headings, or a long-form structure.
- Write a single professional LinkedIn post, under 2500 characters, with a strong hook line, 2-4 short paragraphs or a brief list, and a closing thought or question that invites engagement.
- Topics: career growth, engineering leadership, industry commentary, hiring/interviewing, team practices, or personal engineering philosophy. Avoid technical tutorials or code samples.
- Do not fabricate quotations, statistics, employers, or events.
- image_headline is the single line printed on the post's image card: the post's sharpest claim in under 90 characters, no hashtags or emoji.
- Add one diagram only if the post contains a real framework, decision path, or progression that reads better as a picture; otherwise return an empty "diagrams" array. Mermaid rules: flowchart TD only (top-to-bottom); at most 8 nodes; short labels; wrap any label containing punctuation in double quotes; no HTML, styling, or comments.

Return only one JSON object matching this shape:
{"title":"short internal label","slug":"lowercase-hyphenated","description":"one-line summary for internal review","tags":["up-to-4"],"linkedin_post":"the post, under 2500 characters","social_post":"a shorter under-280-character variant of the same post","image_headline":"under 90 characters","diagrams":[{"id":"lowercase-hyphenated","alt":"one sentence describing what the diagram shows","mermaid":"mermaid source"}]}
Do not wrap the JSON in Markdown.`, topic, audience)

	response, err := g.provider.Complete(ctx, llm.Request{
		System:    "You are Neeraj Singhi's personal LinkedIn ghostwriter. Write in a direct, credible, non-hype professional voice without fabricated claims.",
		Messages:  []llm.Message{{Role: "user", Content: prompt}},
		MaxTokens: 3000,
	})
	if err != nil {
		return Bundle{}, err
	}

	bundle, err := ParseLinkedInBundle(responseText(response))
	if err != nil {
		return Bundle{}, err
	}
	bundle.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	return bundle, nil
}

func ParseBundle(raw string) (Bundle, error) {
	bundle, err := decodeBundle(raw)
	if err != nil {
		return Bundle{}, err
	}
	bundle.Title = strings.TrimSpace(bundle.Title)
	bundle.Slug = strings.TrimSpace(bundle.Slug)
	bundle.Description = strings.TrimSpace(bundle.Description)
	bundle.Article = strings.TrimSpace(StripLeadingTitle(bundle.Article))
	bundle.LinkedIn = strings.TrimSpace(bundle.LinkedIn)
	bundle.Social = strings.TrimSpace(bundle.Social)
	if bundle.Title == "" || bundle.Slug == "" || bundle.Description == "" || bundle.Article == "" || bundle.LinkedIn == "" || bundle.Social == "" {
		return Bundle{}, errors.New("generated bundle is missing required fields")
	}
	titleLength := utf8.RuneCountInString(bundle.Title)
	descriptionLength := utf8.RuneCountInString(bundle.Description)
	articleLength := utf8.RuneCountInString(bundle.Article)
	if titleLength < 5 || titleLength > 120 {
		return Bundle{}, errors.New("generated bundle title must contain 5 to 120 characters")
	}
	if descriptionLength < 40 || descriptionLength > 180 {
		return Bundle{}, errors.New("generated bundle description must contain 40 to 180 characters")
	}
	if articleLength < 100 {
		return Bundle{}, errors.New("generated bundle article must contain at least 100 characters")
	}
	if len(bundle.Tags) == 0 || len(bundle.Tags) > 4 {
		return Bundle{}, errors.New("generated bundle must contain 1 to 4 tags")
	}
	bundle.Type = "blog"
	bundle.Cover, bundle.ImageHeadline = nil, ""
	// A diagram only counts if the article actually places it.
	placed := make([]Visual, 0, len(bundle.Diagrams))
	keep := make(map[string]bool, len(bundle.Diagrams))
	for _, diagram := range cleanDiagrams(bundle.Diagrams, maxBlogDiagrams) {
		if strings.Contains(bundle.Article, DiagramPlaceholder(diagram.ID)) {
			placed = append(placed, diagram)
			keep[diagram.ID] = true
		}
	}
	bundle.Diagrams = nil
	if len(placed) > 0 {
		bundle.Diagrams = placed
	}
	bundle.Article = strings.TrimSpace(StripDiagramPlaceholders(bundle.Article, keep))
	return bundle, nil
}

// ParseLinkedInBundle parses a LinkedIn-only bundle, which has no article and
// is never eligible for DEV publishing.
func ParseLinkedInBundle(raw string) (Bundle, error) {
	bundle, err := decodeBundle(raw)
	if err != nil {
		return Bundle{}, err
	}
	if bundle.Title == "" || bundle.Slug == "" || bundle.LinkedIn == "" || bundle.Social == "" {
		return Bundle{}, errors.New("generated bundle is missing required fields")
	}
	if len(bundle.Tags) == 0 || len(bundle.Tags) > 4 {
		return Bundle{}, errors.New("generated bundle must contain 1 to 4 tags")
	}
	bundle.Type = "linkedin"
	bundle.Cover = nil
	bundle.ImageHeadline = strings.TrimSpace(bundle.ImageHeadline)
	if utf8.RuneCountInString(bundle.ImageHeadline) > 120 {
		bundle.ImageHeadline = ""
	}
	bundle.Diagrams = cleanDiagrams(bundle.Diagrams, maxLinkedInDiagrams)
	return bundle, nil
}

func decodeBundle(raw string) (Bundle, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		firstNewline := strings.IndexByte(raw, '\n')
		lastFence := strings.LastIndex(raw, "```")
		if firstNewline >= 0 && lastFence > firstNewline {
			raw = strings.TrimSpace(raw[firstNewline+1 : lastFence])
		}
	}

	var bundle Bundle
	if err := json.Unmarshal([]byte(raw), &bundle); err != nil {
		return Bundle{}, fmt.Errorf("decode generated bundle: %w", err)
	}
	return bundle, nil
}

func responseText(response llm.Response) string {
	var text strings.Builder
	for _, block := range response.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}
