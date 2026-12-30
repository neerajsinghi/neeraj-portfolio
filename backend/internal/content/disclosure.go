package content

import (
	"fmt"
	"strings"
)

// DEV's AI disclosure levels for an article.
const (
	// AINone: written without AI.
	AINone = "no_ai"
	// AIAssisted: AI was used to write the article.
	AIAssisted = "some_ai"
	// AIGenerated: a model wrote the article and nobody reworked it.
	AIGenerated = "fully_autonomous"

	// DefaultAIDisclosure is what every generated bundle is published as. The
	// author chose some_ai for this pipeline: drafts are his to review and
	// edit as pull requests before release. Set a bundle's ai_disclosure to
	// fully_autonomous or no_ai to label one article differently.
	DefaultAIDisclosure = AIAssisted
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
