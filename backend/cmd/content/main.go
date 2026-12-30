package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"neeraj-portfolio/backend/internal/content"
	llmanthropic "neeraj-portfolio/backend/internal/llm/anthropic"
	"neeraj-portfolio/backend/internal/publisher"
)

// errRepeatedTopic marks a draft rejected for covering a recent topic. It gets
// its own exit code so callers can tell it from a failed API call, which is
// worth retrying.
var errRepeatedTopic = errors.New("draft repeats a recent topic")

const (
	exitRepeatedTopic = 3
	repeatAttempts    = 3
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "content:", err)
		if errors.Is(err, errRepeatedTopic) {
			os.Exit(exitRepeatedTopic)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: content <generate|render|publish|comments> [options]")
	}
	switch args[0] {
	case "generate":
		return generate(ctx, args[1:])
	case "render":
		return render(ctx, args[1:])
	case "publish":
		return publish(ctx, args[1:])
	case "comments":
		return commentsCommand(ctx, args[1:])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func generate(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("generate", flag.ContinueOnError)
	topic := flags.String("topic", "", "article topic")
	audience := flags.String("audience", "", "target audience")
	canonicalBase := flags.String("canonical-base", "", "canonical site base URL when the article already exists there")
	output := flags.String("output", "content/drafts/draft.json", "output JSON path")
	kind := flags.String("type", "blog", "content type: blog or linkedin")
	note := flags.String("note", "", "blog only: a short first-hand note (what happened, numbers, what changed) the article is built on")
	noteFile := flags.String("note-file", "", "blog only: read the note from this file instead of --note")
	recentDir := flags.String("recent-dir", "", "directory of earlier bundles; a draft repeating one of their topics is rejected")
	repeatDays := flags.Int("repeat-days", 90, "how far back --recent-dir is checked for repeated topics")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *kind != "blog" && *kind != "linkedin" {
		return fmt.Errorf("unsupported --type %q (want blog or linkedin)", *kind)
	}
	if *noteFile != "" {
		raw, err := os.ReadFile(*noteFile)
		if err != nil {
			return err
		}
		*note = string(raw)
	}

	var recent []content.Bundle
	if *recentDir != "" {
		var err error
		since := time.Now().UTC().AddDate(0, 0, -*repeatDays)
		if recent, err = content.RecentBundles(*recentDir, since, *output); err != nil {
			return err
		}
	}

	generator := content.NewGenerator(llmanthropic.New())
	rejected := make([]string, 0, repeatAttempts)
	for attempt := 1; ; attempt++ {
		attemptTopic := *topic
		if len(rejected) > 0 {
			attemptTopic += " These subjects were covered recently and must not be written about again, even from another angle: " + strings.Join(rejected, "; ") + ". Choose a different subject."
		}
		var bundle content.Bundle
		var err error
		if *kind == "blog" {
			bundle, err = generator.Generate(ctx, attemptTopic, *audience, *canonicalBase, *note)
		} else {
			bundle, err = generator.GenerateLinkedInOnly(ctx, attemptTopic, *audience)
		}
		if err != nil {
			return err
		}
		earlier, repeated := content.FindRepeat(bundle, recent)
		if !repeated {
			return writeJSON(*output, bundle)
		}
		fmt.Fprintf(os.Stderr, "content: attempt %d: %q repeats %q from the last %d days\n", attempt, bundle.Title, earlier.Title, *repeatDays)
		if attempt == repeatAttempts {
			return fmt.Errorf("%w: %q matches %q after %d attempts", errRepeatedTopic, bundle.Title, earlier.Title, attempt)
		}
		rejected = append(rejected, earlier.Title)
	}
}

// render draws the bundle's cover card and Mermaid diagrams into images-dir
// and rewrites the bundle so its article and visuals point at the public URLs.
func render(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("render", flag.ContinueOnError)
	file := flags.String("file", "", "bundle JSON path")
	repoRoot := flags.String("repo-root", "", "repository root (default: two directories above --file)")
	imagesDir := flags.String("images-dir", "", "image output directory relative to the repository root, for example content/images/2026-03-24")
	baseURL := flags.String("base-url", "", "public URL prefix that serves the repository root")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *file == "" || *imagesDir == "" || *baseURL == "" {
		return errors.New("--file, --images-dir, and --base-url are required")
	}
	bundle, err := readBundle(*file)
	if err != nil {
		return err
	}
	bundle, warnings, err := content.RenderVisuals(ctx, bundle, content.RenderOptions{
		RepoRoot: rootFor(*repoRoot, *file), ImagesDir: *imagesDir, BaseURL: *baseURL,
	})
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		fmt.Fprintln(os.Stderr, "content: warning:", warning)
	}
	return writeJSON(*file, bundle)
}

func readBundle(file string) (content.Bundle, error) {
	var bundle content.Bundle
	raw, err := os.ReadFile(file)
	if err != nil {
		return bundle, err
	}
	return bundle, json.Unmarshal(raw, &bundle)
}

// rootFor resolves the repository root; bundles live in content/drafts, so
// the root is two directories above the bundle file unless overridden.
func rootFor(repoRoot, file string) string {
	if repoRoot != "" {
		return repoRoot
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

func publish(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("publish", flag.ContinueOnError)
	file := flags.String("file", "", "approved bundle JSON path")
	platforms := flags.String("platforms", "devto", "comma-separated: devto,linkedin")
	approve := flags.Bool("approve", false, "confirm public publishing; without this flag DEV receives a draft and LinkedIn is skipped")
	repoRoot := flags.String("repo-root", "", "repository root holding the bundle's images (default: two directories above --file)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return errors.New("--file is required")
	}

	bundle, err := readBundle(*file)
	if err != nil {
		return err
	}
	// Bundle files are written by the generator. One drafted before bundles
	// carried a disclosure still used AI and is published with the default.
	if bundle.Type != "linkedin" && bundle.AIDisclosure == "" {
		bundle.AIDisclosure = content.DefaultAIDisclosure
	}
	// Matches the server's auto-derivation so drafts don't need canonical_url set manually.
	// LinkedIn-only bundles have no blog page, so there is no canonical URL to derive.
	if bundle.Type != "linkedin" && bundle.CanonicalURL == "" && bundle.Slug != "" {
		bundle.CanonicalURL = "https://neerajsinghi.com/blogs/" + bundle.Slug
		bundle.LinkedIn = strings.ReplaceAll(bundle.LinkedIn, "{{CANONICAL_URL}}", bundle.CanonicalURL)
		bundle.Social = strings.ReplaceAll(bundle.Social, "{{CANONICAL_URL}}", bundle.CanonicalURL)
	}

	client := publisher.NewClient(&http.Client{Timeout: 30 * time.Second})
	client.LocalRoot = rootFor(*repoRoot, *file)
	results := make([]publisher.Result, 0)
	for _, platform := range strings.Split(*platforms, ",") {
		switch strings.TrimSpace(platform) {
		case "devto":
			// DEV gets technical articles only; a skipped post still goes to
			// the other platforms.
			if reason := content.DEVSkipReason(bundle); reason != "" {
				fmt.Fprintln(os.Stderr, "content: skipping DEV because", reason)
				continue
			}
			result, err := client.PublishDEV(ctx, bundle, os.Getenv("DEVTO_API_KEY"), *approve)
			if err != nil {
				return err
			}
			results = append(results, result)
			if bundle.CanonicalURL == "" && result.URL != "" {
				bundle.CanonicalURL = result.URL
				bundle.LinkedIn = strings.ReplaceAll(bundle.LinkedIn, "{{CANONICAL_URL}}", result.URL)
				bundle.Social = strings.ReplaceAll(bundle.Social, "{{CANONICAL_URL}}", result.URL)
			}
		case "linkedin":
			if !*approve {
				fmt.Fprintln(os.Stderr, "content: skipping LinkedIn because --approve was not provided")
				continue
			}
			result, err := client.PublishLinkedIn(ctx, bundle, os.Getenv("LINKEDIN_ACCESS_TOKEN"), os.Getenv("LINKEDIN_AUTHOR_URN"), os.Getenv("LINKEDIN_VERSION"))
			if err != nil {
				return err
			}
			results = append(results, result)
		case "":
		default:
			return fmt.Errorf("unsupported platform %q", platform)
		}
	}
	return json.NewEncoder(os.Stdout).Encode(results)
}

func writeJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}
