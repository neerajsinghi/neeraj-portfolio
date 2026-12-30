package content

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// A draft repeats an earlier one when they share at least this many
	// distinctive title words and those words are at least this share of the
	// shorter title.
	repeatMinShared  = 3
	repeatMinOverlap = 0.5
)

// repeatStopWords carry no topic: grammar, and words that appear in most
// titles on this blog regardless of subject.
var repeatStopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "without": true, "from": true,
	"into": true, "that": true, "this": true, "your": true, "you": true, "how": true,
	"why": true, "what": true, "when": true, "where": true, "are": true, "was": true,
	"not": true, "can": true, "does": true, "did": true, "its": true, "under": true,
	"over": true, "before": true, "after": true, "than": true, "about": true, "actually": true,
	"go": true, "golang": true, "production": true, "backend": true, "service": true,
	"services": true, "system": true, "systems": true, "engineering": true, "engineer": true,
	"engineers": true, "design": true, "using": true, "problem": true, "trap": true,
	"boundary": true, "tradeoff": true, "tradeoffs": true, "microservices": true,
}

// topicWords returns the distinctive words of a bundle's title and slug.
func topicWords(bundle Bundle) map[string]bool {
	words := make(map[string]bool)
	fields := strings.FieldsFunc(strings.ToLower(bundle.Title+" "+bundle.Slug), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	for _, word := range fields {
		if len(word) < 3 || repeatStopWords[word] {
			continue
		}
		// Fold simple plurals so "queue" and "queues" count as one word.
		if len(word) > 4 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") {
			word = strings.TrimSuffix(word, "s")
		}
		words[word] = true
	}
	return words
}

// SameTopic reports whether two bundles cover the same subject, judged by the
// distinctive words their titles and slugs share.
func SameTopic(a, b Bundle) bool {
	left, right := topicWords(a), topicWords(b)
	shorter := len(left)
	if len(right) < shorter {
		shorter = len(right)
	}
	if shorter == 0 {
		return false
	}
	shared := 0
	for word := range left {
		if right[word] {
			shared++
		}
	}
	return shared >= repeatMinShared && float64(shared)/float64(shorter) >= repeatMinOverlap
}

// FindRepeat returns the first earlier bundle of the same type that covers the
// same topic as the candidate.
func FindRepeat(candidate Bundle, earlier []Bundle) (Bundle, bool) {
	for _, other := range earlier {
		if bundleType(other) == bundleType(candidate) && SameTopic(candidate, other) {
			return other, true
		}
	}
	return Bundle{}, false
}

func bundleType(bundle Bundle) string {
	if bundle.Type == "" {
		return "blog"
	}
	return bundle.Type
}

// RecentBundles loads the bundles in dir dated on or after since, skipping
// the file at exclude (the draft being written). A bundle's date is its
// created_at, falling back to a YYYY-MM-DD file name. Unreadable and undated
// files are ignored: the repeat check must not block generation on old junk.
func RecentBundles(dir string, since time.Time, exclude string) ([]Bundle, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	excluded, _ := filepath.Abs(exclude)
	bundles := make([]Bundle, 0, len(paths))
	for _, path := range paths {
		if absolute, _ := filepath.Abs(path); exclude != "" && absolute == excluded {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var bundle Bundle
		if json.Unmarshal(raw, &bundle) != nil || bundle.Title == "" {
			continue
		}
		created, err := time.Parse(time.RFC3339, bundle.CreatedAt)
		if err != nil {
			created, err = time.Parse("2006-01-02", strings.TrimSuffix(filepath.Base(path), ".json"))
			if err != nil {
				continue
			}
		}
		if !created.Before(since) {
			bundles = append(bundles, bundle)
		}
	}
	return bundles, nil
}
