package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// SemanticsSuite names the opt-in parameter-semantics observation suite.
const SemanticsSuite = "semantics-v1"

// SemanticsCallJSON is one semantic observation request in JSON form.
type SemanticsCallJSON struct {
	Kind            string             `json:"kind"`
	HTTPStatus      int                `json:"http_status"`
	Content         string             `json:"content,omitempty"`
	OutputTokens    int                `json:"output_tokens,omitempty"`
	ReasoningTokens *int               `json:"reasoning_tokens,omitempty"`
	Error           string             `json:"error,omitempty"`
	Exchange        *registry.Exchange `json:"exchange,omitempty"`
}

// SemanticsJSONReport is one (model, api_format) semantics observation report.
type SemanticsJSONReport struct {
	Model     string              `json:"model"`
	BaseURL   string              `json:"base_url"`
	APIFormat string              `json:"api_format"`
	Suite     string              `json:"suite"`
	Calls     []SemanticsCallJSON `json:"calls"`
	Facts     map[string]string   `json:"facts"`
	Failed    int                 `json:"failed"`
	ElapsedMS int64               `json:"elapsed_ms"`
}

// SemanticsReport is one format/model semantic observation run.
type SemanticsReport struct {
	CaseID  string
	Calls   []SemanticsCallJSON
	Facts   map[string]string
	Failed  int
	Elapsed time.Duration
}

// SemanticJSON converts the observation report into JSON form.
func (r SemanticsReport) SemanticJSON(model, baseURL, apiFormat string) SemanticsJSONReport {
	return SemanticsJSONReport{
		Model:     model,
		BaseURL:   baseURL,
		APIFormat: apiFormat,
		Suite:     SemanticsSuite,
		Calls:     r.Calls,
		Facts:     r.Facts,
		Failed:    r.Failed,
		ElapsedMS: r.Elapsed.Milliseconds(),
	}
}

func semanticError(res *registry.SemanticResult) string {
	if res == nil {
		return "no result"
	}
	if res.Err != nil {
		return res.Err.Error()
	}
	if res.Exchange.Incomplete {
		return "incomplete exchange"
	}
	if res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return fmt.Sprintf("HTTP %d", res.Exchange.HTTPStatus)
	}
	return ""
}

func semanticHasExchange(ex registry.Exchange) bool {
	return ex.HTTPStatus != 0 || len(ex.Request) > 0 || ex.Raw != "" || ex.Err != ""
}

func semanticJSONInt(raw json.RawMessage) (int, bool) {
	var n int
	if json.Unmarshal(raw, &n) == nil && n >= 0 {
		return n, true
	}
	return 0, false
}

// semanticTokens extracts the output-token count and a reasoning/thinking
// token count (when reported) from a raw usage object.
func semanticTokens(raw json.RawMessage) (output, reasoning int, hasOutput, hasReasoning bool) {
	if len(raw) == 0 {
		return 0, 0, false, false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return 0, 0, false, false
	}
	for _, key := range []string{"completion_tokens", "output_tokens"} {
		if v, ok := m[key]; ok {
			if n, ok := semanticJSONInt(v); ok {
				output, hasOutput = n, true
				break
			}
		}
	}
	nested := func(objKey, field string) (int, bool) {
		v, ok := m[objKey]
		if !ok {
			return 0, false
		}
		var sub map[string]json.RawMessage
		if json.Unmarshal(v, &sub) != nil {
			return 0, false
		}
		fv, ok := sub[field]
		if !ok {
			return 0, false
		}
		return semanticJSONInt(fv)
	}
	for _, path := range [][2]string{
		{"completion_tokens_details", "reasoning_tokens"},
		{"output_tokens_details", "reasoning_tokens"},
		{"output_tokens_details", "thinking_tokens"},
	} {
		if n, ok := nested(path[0], path[1]); ok {
			return output, n, hasOutput, true
		}
	}
	return output, 0, hasOutput, false
}

func semanticCompare(high, low int) string {
	switch {
	case high > low:
		return "more"
	case high < low:
		return "less"
	default:
		return "same"
	}
}

func semanticBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func semanticDistinct(contents []string) int {
	seen := map[string]bool{}
	for _, c := range contents {
		seen[strings.TrimSpace(c)] = true
	}
	return len(seen)
}

// semanticGroupDistinct returns the distinct-answer count for a sample group
// when every sample succeeded.
func semanticGroupDistinct(results []*registry.SemanticResult) (int, bool) {
	for _, res := range results {
		if semanticError(res) != "" {
			return 0, false
		}
	}
	contents := make([]string, 0, len(results))
	for _, res := range results {
		contents = append(contents, res.Content)
	}
	return semanticDistinct(contents), true
}

// RunSemantics runs the opt-in parameter-semantics observation requests:
// reasoning effort low/high on a pinned answer prompt, temperature 0
// repeatability, high-temperature diversity, and low top_p consistency.
// Semantic facts are recorded for observation only; request errors increment
// Failed and turn affected facts into "n/a".
func RunSemantics(ctx context.Context, sc registry.SemanticCase, model string) SemanticsReport {
	start := time.Now()
	r := SemanticsReport{CaseID: sc.ID(), Facts: map[string]string{}}
	for _, key := range []string{
		"low_answer_ok", "high_answer_ok",
		"low_output_tokens", "high_output_tokens",
		"low_reasoning_tokens", "high_reasoning_tokens",
		"high_effort_reasoning", "high_effort_output",
		"temp0_consistent", "temp0_distinct",
		"temp_high_varies", "temp_high_distinct",
		"top_p_low_consistent", "top_p_low_distinct",
	} {
		r.Facts[key] = "n/a"
	}
	call := func(kind registry.SemanticKind, prompt string) *registry.SemanticResult {
		res := sc.RunSemantic(ctx, model, registry.SemanticRequest{Kind: kind, Prompt: prompt})
		jc := SemanticsCallJSON{Kind: string(kind)}
		errText := semanticError(res)
		if res != nil {
			jc.HTTPStatus = res.Exchange.HTTPStatus
			content := strings.TrimSpace(res.Content)
			if len(content) > 200 {
				content = content[:200] + "..."
			}
			jc.Content = content
			output, reasoning, hasOutput, hasReasoning := semanticTokens(res.Exchange.Usage)
			if hasOutput {
				jc.OutputTokens = output
			}
			if hasReasoning {
				rv := reasoning
				jc.ReasoningTokens = &rv
			}
			if semanticHasExchange(res.Exchange) {
				ex := res.Exchange
				jc.Exchange = &ex
			}
		}
		if errText != "" {
			jc.Error = errText
			r.Failed++
		}
		r.Calls = append(r.Calls, jc)
		return res
	}

	low := call(registry.SemanticReasoningLow, cases.SemanticReasoningPrompt)
	high := call(registry.SemanticReasoningHigh, cases.SemanticReasoningPrompt)
	if semanticError(low) == "" && semanticError(high) == "" {
		r.Facts["low_answer_ok"] = semanticBool(cases.SemanticAnswerOK(low.Content))
		r.Facts["high_answer_ok"] = semanticBool(cases.SemanticAnswerOK(high.Content))
		lo, lr, lho, lhr := semanticTokens(low.Exchange.Usage)
		ho, hr, hho, hhr := semanticTokens(high.Exchange.Usage)
		if lho && hho {
			r.Facts["low_output_tokens"] = strconv.Itoa(lo)
			r.Facts["high_output_tokens"] = strconv.Itoa(ho)
			r.Facts["high_effort_output"] = semanticCompare(ho, lo)
		}
		if lhr && hhr {
			r.Facts["low_reasoning_tokens"] = strconv.Itoa(lr)
			r.Facts["high_reasoning_tokens"] = strconv.Itoa(hr)
			r.Facts["high_effort_reasoning"] = semanticCompare(hr, lr)
		}
	}

	temp0 := make([]*registry.SemanticResult, 0, cases.SemanticTemperatureZeroSamples)
	for i := 0; i < cases.SemanticTemperatureZeroSamples; i++ {
		temp0 = append(temp0, call(registry.SemanticTemperatureZero, cases.SemanticSamplingPrompt))
	}
	tempHigh := make([]*registry.SemanticResult, 0, cases.SemanticTemperatureHighSamples)
	for i := 0; i < cases.SemanticTemperatureHighSamples; i++ {
		tempHigh = append(tempHigh, call(registry.SemanticTemperatureHigh, cases.SemanticSamplingPrompt))
	}
	topPLow := make([]*registry.SemanticResult, 0, cases.SemanticTopPLowSamples)
	for i := 0; i < cases.SemanticTopPLowSamples; i++ {
		topPLow = append(topPLow, call(registry.SemanticTopPLow, cases.SemanticSamplingPrompt))
	}

	if distinct, ok := semanticGroupDistinct(temp0); ok {
		r.Facts["temp0_distinct"] = fmt.Sprintf("%d/%d", distinct, len(temp0))
		r.Facts["temp0_consistent"] = semanticBool(distinct == 1)
	}
	if distinct, ok := semanticGroupDistinct(tempHigh); ok {
		r.Facts["temp_high_distinct"] = fmt.Sprintf("%d/%d", distinct, len(tempHigh))
		r.Facts["temp_high_varies"] = semanticBool(distinct >= 2)
	}
	if distinct, ok := semanticGroupDistinct(topPLow); ok {
		r.Facts["top_p_low_distinct"] = fmt.Sprintf("%d/%d", distinct, len(topPLow))
		r.Facts["top_p_low_consistent"] = semanticBool(distinct == 1)
	}
	r.Elapsed = time.Since(start)
	return r
}

// FormatSemanticsReport renders the observation-only semantics text report.
func FormatSemanticsReport(r SemanticsReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s  (%s, observation-only)\n", r.CaseID, SemanticsSuite)
	fmt.Fprintf(&b, "    reasoning: low answer_ok=%s tokens=%s reasoning=%s; high answer_ok=%s tokens=%s reasoning=%s; high_effort reasoning=%s output=%s\n",
		r.Facts["low_answer_ok"], r.Facts["low_output_tokens"], r.Facts["low_reasoning_tokens"],
		r.Facts["high_answer_ok"], r.Facts["high_output_tokens"], r.Facts["high_reasoning_tokens"],
		r.Facts["high_effort_reasoning"], r.Facts["high_effort_output"])
	fmt.Fprintf(&b, "    temperature: temp0 consistent=%s distinct=%s; temp_high varies=%s distinct=%s\n",
		r.Facts["temp0_consistent"], r.Facts["temp0_distinct"],
		r.Facts["temp_high_varies"], r.Facts["temp_high_distinct"])
	fmt.Fprintf(&b, "    top_p: low consistent=%s distinct=%s\n",
		r.Facts["top_p_low_consistent"], r.Facts["top_p_low_distinct"])
	fmt.Fprintf(&b, "    failed: %d/%d\n", r.Failed, len(r.Calls))
	fmt.Fprintf(&b, "    elapsed: %s\n", r.Elapsed.Round(100*time.Millisecond))
	return b.String()
}
