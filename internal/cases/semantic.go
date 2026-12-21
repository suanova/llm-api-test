package cases

import "strings"

// Parameter-semantics observation fixtures (semantics-v1). These are
// observation-only probes: they record behavior facts rather than forming a
// pass/fail gate.
const (
	SemanticReasoningPrompt = "Compute the sum of all integers from 1 to 200 that are divisible by 3 but not by 5. Reason carefully. Reply with only the integer."
	SemanticReasoningAnswer = "5268"
	SemanticSamplingPrompt  = "Reply with only one word chosen at random from: apple banana cherry delta echo forest."

	SemanticTemperatureZeroSamples = 3
	SemanticTemperatureHighSamples = 4
	SemanticTopPLowSamples         = 4
	SemanticTemperatureHigh        = 1.0
	SemanticTopPLow                = 0.01
)

// SemanticAnswerOK reports whether content matches the reasoning prompt's
// pinned integer answer after trimming whitespace.
func SemanticAnswerOK(content string) bool {
	return strings.TrimSpace(content) == SemanticReasoningAnswer
}
