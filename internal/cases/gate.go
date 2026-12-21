package cases

import (
	"fmt"
	"strings"
	"time"
)

// GateTier is one input-length tier of the TTFT gate scenario defined in the
// supplier onboarding standard appendix A.5.1/A.5.2.
type GateTier struct {
	Name        string
	LowerTokens int
	UpperTokens int
	P50Limit    time.Duration
	P90Limit    time.Duration
	P99Limit    time.Duration
}

// GateTiers returns the six input-length tiers in threshold-table order.
func GateTiers() []GateTier {
	return []GateTier{
		{Name: "lt6k", LowerTokens: 0, UpperTokens: 6000, P50Limit: 2 * time.Second, P90Limit: 5 * time.Second, P99Limit: 10 * time.Second},
		{Name: "6-16k", LowerTokens: 6000, UpperTokens: 16000, P50Limit: 3 * time.Second, P90Limit: 6 * time.Second, P99Limit: 12 * time.Second},
		{Name: "16-32k", LowerTokens: 16000, UpperTokens: 32000, P50Limit: 4 * time.Second, P90Limit: 8 * time.Second, P99Limit: 15 * time.Second},
		{Name: "32-64k", LowerTokens: 32000, UpperTokens: 64000, P50Limit: 6 * time.Second, P90Limit: 12 * time.Second, P99Limit: 20 * time.Second},
		{Name: "64-128k", LowerTokens: 64000, UpperTokens: 128000, P50Limit: 10 * time.Second, P90Limit: 20 * time.Second, P99Limit: 35 * time.Second},
		{Name: "128-256k", LowerTokens: 128000, UpperTokens: 256000, P50Limit: 20 * time.Second, P90Limit: 35 * time.Second, P99Limit: 60 * time.Second},
	}
}

// GateTierByName looks up a gate tier by its CLI name.
func GateTierByName(name string) (GateTier, bool) {
	for _, t := range GateTiers() {
		if t.Name == name {
			return t, true
		}
	}
	return GateTier{}, false
}

// GateSuffix returns the per-request unique tail of a TTFT gate prompt. It
// stays far below the 300-token limit and asks for long output so generation
// runs to the fixed 1000-token cap.
func GateSuffix(seq int) string {
	return fmt.Sprintf("Sample %06d. Continue the document above with a detailed technical section about each item. Write about 1000 tokens without stopping early.", seq)
}

// GatePrefix returns the shared, deterministic prefix of a TTFT gate prompt,
// sized so prefix + suffix come to about sampleInput tokens (the same ~1.33
// tokens per word estimate as FillerPrompt). All requests in one tier run
// share it so the provider's prefix cache can serve it.
func GatePrefix(sampleInput int) string {
	suffixWords := len(strings.Fields(GateSuffix(0)))
	suffixTokens := (suffixWords*4 + 2) / 3
	targetTokens := max(sampleInput-suffixTokens, 1)
	targetWords := max(targetTokens*3/4, 1)
	var b strings.Builder
	for i, words := 1, 0; words < targetWords; i++ {
		line := fmt.Sprintf("Item %d: %s\n", i, fillerSentences[i%len(fillerSentences)])
		b.WriteString(line)
		words += len(strings.Fields(line))
	}
	return b.String()
}

// GatePromptText joins the shared prefix and unique tail into one prompt
// string for chat and responses.
func GatePromptText(prefix, suffix string) string {
	return prefix + "\n" + suffix
}
