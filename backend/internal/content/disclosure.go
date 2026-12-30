package content

import (
	"fmt"
	"strings"
)

// DEV's AI disclosure levels for an article.
const (
	// AINone: written without AI.
	AINone = "no_ai"
	// AIAssisted: AI helped, and a person wrote or reworked the article.
	AIAssisted = "some_ai"
	// AIGenerated: a model wrote the article and nobody reworked it. Every
	// generated bundle starts here; change the bundle's ai_disclosure to
	// some_ai only after rewriting the article yourself.
	AIGenerated = "fully_autonomous"
)

// DEVAIDisclosure returns the bundle's disclosure level for DEV, or "" when
// the bundle does not state one. An unknown value is an error rather than a
// silent "not disclosed".
func (bundle Bundle) DEVAIDisclosure() (string, error) {
	level := strings.ToLower(strings.TrimSpace(bundle.AIDisclosure))
	switch level {
	case "", AINone, AIAssisted, AIGenerated:
		return level, nil
	}
	return "", fmt.Errorf("ai_disclosure must be %s, %s, or %s; got %q", AINone, AIAssisted, AIGenerated, bundle.AIDisclosure)
}
