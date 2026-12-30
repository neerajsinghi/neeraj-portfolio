package content

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	// An article cover is 1500x630, DEV's 1000:420 cover ratio, so DEV shows
	// it uncropped. A LinkedIn-only cover stays 1200x630, the 1.91:1 shape
	// LinkedIn shows largest. Text always sits in a centred 1200x630 area.
	coverWideWidth = 1500
	coverSafeWidth = 1200
	coverHeight    = 630
	coverMargin    = 80
	// coverFooterGap is the least space kept between the byline and the tags.
	coverFooterGap = 48
)

var (
	coverBackgroundTop    = color.RGBA{0x0B, 0x0F, 0x1A, 0xFF}
	coverBackgroundBottom = color.RGBA{0x16, 0x20, 0x3A, 0xFF}
	coverText             = color.RGBA{0xE8, 0xED, 0xF9, 0xFF}
	coverMuted            = color.RGBA{0x9A, 0xA5, 0xBF, 0xFF}
	coverTeal             = color.RGBA{0x4F, 0xD1, 0xC5, 0xFF}
	coverAmber            = color.RGBA{0xF4, 0xB8, 0x68, 0xFF}
)

// DiagramRenderer turns Mermaid source into a PNG file at outputPath.
type DiagramRenderer func(ctx context.Context, source, outputPath string) error

// RenderOptions says where rendered images go. ImagesDir is relative to
// RepoRoot; BaseURL is the public prefix that serves RepoRoot.
type RenderOptions struct {
	RepoRoot  string
	ImagesDir string
	BaseURL   string
	Diagram   DiagramRenderer
}

// RenderVisuals draws the cover card, renders each Mermaid diagram, and swaps
// the article's diagram placeholders for Markdown images. A diagram that fails
// to render is dropped and reported in the returned warnings; the bundle stays
// publishable without it.
func RenderVisuals(ctx context.Context, bundle Bundle, options RenderOptions) (Bundle, []string, error) {
	if options.ImagesDir == "" || options.BaseURL == "" {
		return Bundle{}, nil, errors.New("images dir and base URL are required")
	}
	if options.Diagram == nil {
		options.Diagram = MermaidCLI
	}
	directory := filepath.Join(options.RepoRoot, filepath.FromSlash(options.ImagesDir))
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return Bundle{}, nil, err
	}
	locate := func(name string) (string, string, string) {
		relative := path.Join(filepath.ToSlash(options.ImagesDir), name)
		return filepath.Join(directory, name), relative, strings.TrimRight(options.BaseURL, "/") + "/" + relative
	}

	headline, kicker := bundle.Title, "ENGINEERING BLOG"
	if bundle.Type == "linkedin" {
		kicker = "ENGINEERING NOTES"
		if bundle.ImageHeadline != "" {
			headline = bundle.ImageHeadline
		}
	}
	cover, err := CoverPNG(headline, kicker, bundle.Tags, bundle.Type != "linkedin")
	if err != nil {
		return Bundle{}, nil, fmt.Errorf("draw cover: %w", err)
	}
	file, relative, url := locate("cover.png")
	if err := os.WriteFile(file, cover, 0o644); err != nil {
		return Bundle{}, nil, err
	}
	bundle.Cover = &Visual{ID: "cover", Alt: headline, Path: relative, URL: url}

	var warnings []string
	rendered := make([]Visual, 0, len(bundle.Diagrams))
	keep := make(map[string]bool, len(bundle.Diagrams))
	for _, diagram := range bundle.Diagrams {
		if diagram.Mermaid == "" {
			if diagram.Rendered() {
				rendered = append(rendered, diagram)
			}
			continue
		}
		file, relative, url := locate(diagram.ID + ".png")
		if err := options.Diagram(ctx, diagram.Mermaid, file); err != nil {
			_ = os.Remove(file)
			warnings = append(warnings, fmt.Sprintf("dropped diagram %q: %v", diagram.ID, err))
			continue
		}
		diagram.Path, diagram.URL = relative, url
		if diagram.Alt == "" {
			diagram.Alt = "Diagram for " + bundle.Title
		}
		bundle.Article = strings.ReplaceAll(bundle.Article, DiagramPlaceholder(diagram.ID), "!["+markdownAlt(diagram.Alt)+"]("+url+")")
		rendered = append(rendered, diagram)
		keep[diagram.ID] = true
	}
	bundle.Diagrams = nil
	if len(rendered) > 0 {
		bundle.Diagrams = rendered
	}
	bundle.Article = strings.TrimSpace(StripDiagramPlaceholders(bundle.Article, nil))
	return bundle, warnings, nil
}

func markdownAlt(alt string) string {
	return strings.NewReplacer("[", "(", "]", ")", "\n", " ").Replace(alt)
}

// MermaidCLI renders with mermaid-cli (`mmdc`). MERMAID_CLI overrides the
// binary and MERMAID_PUPPETEER_CONFIG passes a puppeteer config, which CI
// needs to launch Chromium without a sandbox.
func MermaidCLI(ctx context.Context, source, outputPath string) error {
	binary := os.Getenv("MERMAID_CLI")
	if binary == "" {
		binary = "mmdc"
	}
	input, err := os.CreateTemp("", "diagram-*.mmd")
	if err != nil {
		return err
	}
	defer os.Remove(input.Name())
	if _, err := input.WriteString(source); err != nil {
		input.Close()
		return err
	}
	if err := input.Close(); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	args := []string{"--input", input.Name(), "--output", outputPath, "--backgroundColor", "white", "--scale", "2", "--quiet"}
	if config := os.Getenv("MERMAID_PUPPETEER_CONFIG"); config != "" {
		args = append(args, "--puppeteerConfigFile", config)
	}
	output, err := exec.CommandContext(ctx, binary, args...).CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		return fmt.Errorf("%s: %w: %s", binary, err, detail)
	}
	if info, err := os.Stat(outputPath); err != nil || info.Size() == 0 {
		return errors.New("mermaid produced no image")
	}
	return nil
}

// CoverPNG draws a title card: 1500x630 when wide, DEV's cover ratio, and
// 1200x630 otherwise. Either way the text sits in a centred 1200x630 area,
// so a 1.91:1 link-preview crop of the wide card loses none of it.
func CoverPNG(headline, kicker string, tags []string, wide bool) ([]byte, error) {
	headline = strings.Join(strings.Fields(headline), " ")
	if headline == "" {
		return nil, errors.New("headline is required")
	}
	bold, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, err
	}
	mono, err := opentype.Parse(gomono.TTF)
	if err != nil {
		return nil, err
	}

	width := coverSafeWidth
	if wide {
		width = coverWideWidth
	}
	// left and right bound the text column.
	left := (width-coverSafeWidth)/2 + coverMargin
	right := width - left

	canvas := image.NewRGBA(image.Rect(0, 0, width, coverHeight))
	for y := 0; y < coverHeight; y++ {
		shade := blend(coverBackgroundTop, coverBackgroundBottom, float64(y)/float64(coverHeight-1))
		draw.Draw(canvas, image.Rect(0, y, width, y+1), image.NewUniform(shade), image.Point{}, draw.Src)
	}
	draw.Draw(canvas, image.Rect(0, 0, width, 10), image.NewUniform(coverTeal), image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(left, 150, left+72, 156), image.NewUniform(coverAmber), image.Point{}, draw.Src)

	small, err := newFace(mono, 26)
	if err != nil {
		return nil, err
	}
	defer small.Close()
	drawText(canvas, small, coverTeal, left, 120, kicker)
	const byline = "Neeraj Singhi  ·  neerajsinghi.com"
	drawText(canvas, small, coverMuted, left, coverHeight-70, byline)
	// Tags sit right-aligned on the byline's row and must stop short of it.
	room := right - left - font.MeasureString(small, byline).Ceil() - coverFooterGap
	if label := tagLine(small, tags, room); label != "" {
		width := font.MeasureString(small, label).Ceil()
		drawText(canvas, small, coverAmber, right-width, coverHeight-70, label)
	}

	// Shrink the headline until it fits the space between kicker and footer.
	const top, bottom = 190, coverHeight - 130
	for _, size := range []float64{76, 68, 60, 52, 46, 40, 34} {
		face, err := newFace(bold, size)
		if err != nil {
			return nil, err
		}
		lines := wrapText(face, headline, right-left)
		lineHeight := int(size * 1.22)
		if len(lines)*lineHeight <= bottom-top || size == 34 {
			if limit := (bottom - top) / lineHeight; len(lines) > limit {
				lines = lines[:limit]
				lines[limit-1] = strings.TrimRight(lines[limit-1], " .,;:") + "…"
			}
			baseline := top + (bottom-top-len(lines)*lineHeight)/2 + int(size)
			for index, line := range lines {
				drawText(canvas, face, coverText, left, baseline+index*lineHeight, line)
			}
			face.Close()
			break
		}
		face.Close()
	}

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func newFace(parsed *opentype.Font, size float64) (font.Face, error) {
	return opentype.NewFace(parsed, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
}

func drawText(canvas draw.Image, face font.Face, shade color.Color, x, baseline int, text string) {
	drawer := font.Drawer{Dst: canvas, Src: image.NewUniform(shade), Face: face, Dot: fixed.P(x, baseline)}
	drawer.DrawString(text)
}

func wrapText(face font.Face, text string, maxWidth int) []string {
	var lines []string
	current := ""
	for _, word := range strings.Fields(text) {
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}
		if current != "" && font.MeasureString(face, candidate).Ceil() > maxWidth {
			lines = append(lines, current)
			current = word
			continue
		}
		current = candidate
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

// tagLine joins up to three hashtags and drops trailing ones until the line
// fits maxWidth, so long tags never run into the byline beside them.
func tagLine(face font.Face, tags []string, maxWidth int) string {
	parts := make([]string, 0, 3)
	for _, tag := range tags {
		tag = strings.TrimSpace(strings.ToLower(tag))
		if tag == "" || len(parts) == 3 {
			continue
		}
		parts = append(parts, "#"+strings.ReplaceAll(tag, " ", ""))
	}
	for len(parts) > 0 {
		label := strings.Join(parts, "  ")
		if font.MeasureString(face, label).Ceil() <= maxWidth {
			return label
		}
		parts = parts[:len(parts)-1]
	}
	return ""
}

func blend(from, to color.RGBA, ratio float64) color.RGBA {
	mix := func(a, b uint8) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*ratio) }
	return color.RGBA{mix(from.R, to.R), mix(from.G, to.G), mix(from.B, to.B), 0xFF}
}
