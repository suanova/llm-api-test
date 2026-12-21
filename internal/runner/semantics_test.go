package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"llm-api-test/internal/registry"
)

type fakeSemanticCase struct {
	results map[registry.SemanticKind][]*registry.SemanticResult
	calls   map[registry.SemanticKind]int
}

func (f *fakeSemanticCase) ID() string   { return "chat:semantics" }
func (f *fakeSemanticCase) Desc() string { return "fake semantics" }

func (f *fakeSemanticCase) RunSemantic(_ context.Context, _ string, req registry.SemanticRequest) *registry.SemanticResult {
	if f.calls == nil {
		f.calls = map[registry.SemanticKind]int{}
	}
	i := f.calls[req.Kind]
	f.calls[req.Kind] = i + 1
	list := f.results[req.Kind]
	if i < len(list) {
		return list[i]
	}
	if len(list) > 0 {
		return list[len(list)-1]
	}
	return &registry.SemanticResult{Err: errFakeMissing}
}

type fakeSemanticErr string

func (e fakeSemanticErr) Error() string { return string(e) }

const errFakeMissing = fakeSemanticErr("missing fake semantic result")

func semanticResult(content, usage string, err error) *registry.SemanticResult {
	res := &registry.SemanticResult{Content: content, Err: err, Exchange: registry.Exchange{HTTPStatus: 200, Usage: json.RawMessage(usage)}}
	if err != nil {
		res.Exchange.HTTPStatus = 400
	}
	return res
}

func TestRunSemanticsFacts(t *testing.T) {
	lowUsage := `{"completion_tokens":50,"completion_tokens_details":{"reasoning_tokens":40}}`
	highUsage := `{"completion_tokens":80,"completion_tokens_details":{"reasoning_tokens":70}}`
	f := &fakeSemanticCase{results: map[registry.SemanticKind][]*registry.SemanticResult{
		registry.SemanticReasoningLow:  {semanticResult("5268", lowUsage, nil)},
		registry.SemanticReasoningHigh: {semanticResult("5268", highUsage, nil)},
		registry.SemanticTemperatureZero: {
			semanticResult("delta", `{"completion_tokens":1}`, nil),
			semanticResult("delta", `{"completion_tokens":1}`, nil),
			semanticResult("delta", `{"completion_tokens":1}`, nil),
		},
		registry.SemanticTemperatureHigh: {
			semanticResult("delta", `{"completion_tokens":1}`, nil),
			semanticResult("echo", `{"completion_tokens":1}`, nil),
			semanticResult("delta", `{"completion_tokens":1}`, nil),
			semanticResult("forest", `{"completion_tokens":1}`, nil),
		},
		registry.SemanticTopPLow: {
			semanticResult("delta", `{"completion_tokens":1}`, nil),
			semanticResult("delta", `{"completion_tokens":1}`, nil),
			semanticResult("delta", `{"completion_tokens":1}`, nil),
			semanticResult("delta", `{"completion_tokens":1}`, nil),
		},
	}}
	rep := RunSemantics(context.Background(), f, "m")
	if rep.Failed != 0 {
		t.Fatalf("Failed = %d, want 0", rep.Failed)
	}
	if len(rep.Calls) != 13 {
		t.Fatalf("Calls = %d, want 13", len(rep.Calls))
	}
	want := map[string]string{
		"low_answer_ok":         "true",
		"high_answer_ok":        "true",
		"low_output_tokens":     "50",
		"high_output_tokens":    "80",
		"low_reasoning_tokens":  "40",
		"high_reasoning_tokens": "70",
		"high_effort_output":    "more",
		"high_effort_reasoning": "more",
		"temp0_consistent":      "true",
		"temp0_distinct":        "1/3",
		"temp_high_varies":      "true",
		"temp_high_distinct":    "3/4",
		"top_p_low_consistent":  "true",
		"top_p_low_distinct":    "1/4",
	}
	for k, v := range want {
		if got := rep.Facts[k]; got != v {
			t.Errorf("fact %s = %q, want %q", k, got, v)
		}
	}
	text := FormatSemanticsReport(rep)
	for _, part := range []string{"semantics-v1", "observation-only", "high_effort reasoning=more", "temp_high varies=true", "failed: 0/13"} {
		if !strings.Contains(text, part) {
			t.Errorf("text report missing %q:\n%s", part, text)
		}
	}
}

func TestRunSemanticsRequestFailure(t *testing.T) {
	f := &fakeSemanticCase{results: map[registry.SemanticKind][]*registry.SemanticResult{
		registry.SemanticReasoningLow:  {semanticResult("5268", `{"output_tokens":10,"output_tokens_details":{"thinking_tokens":5}}`, nil)},
		registry.SemanticReasoningHigh: {semanticResult("5268", `{"output_tokens":20,"output_tokens_details":{"thinking_tokens":15}}`, nil)},
		registry.SemanticTemperatureZero: {
			semanticResult("delta", `{"output_tokens":1}`, nil),
			semanticResult("", "", fakeSemanticErr("HTTP 500")),
			semanticResult("delta", `{"output_tokens":1}`, nil),
		},
		registry.SemanticTemperatureHigh: {
			semanticResult("delta", `{"output_tokens":1}`, nil),
			semanticResult("echo", `{"output_tokens":1}`, nil),
			semanticResult("echo", `{"output_tokens":1}`, nil),
			semanticResult("echo", `{"output_tokens":1}`, nil),
		},
		registry.SemanticTopPLow: {
			semanticResult("delta", `{"output_tokens":1}`, nil),
			semanticResult("delta", `{"output_tokens":1}`, nil),
			semanticResult("delta", `{"output_tokens":1}`, nil),
			semanticResult("delta", `{"output_tokens":1}`, nil),
		},
	}}
	rep := RunSemantics(context.Background(), f, "m")
	if rep.Failed != 1 {
		t.Fatalf("Failed = %d, want 1", rep.Failed)
	}
	if rep.Facts["temp0_consistent"] != "n/a" || rep.Facts["temp0_distinct"] != "n/a" {
		t.Errorf("temp0 facts = %q/%q, want n/a after a failed sample", rep.Facts["temp0_consistent"], rep.Facts["temp0_distinct"])
	}
	if rep.Facts["high_effort_reasoning"] != "more" {
		t.Errorf("high_effort_reasoning = %q, want more via thinking_tokens fallback", rep.Facts["high_effort_reasoning"])
	}
	if rep.Facts["high_effort_output"] != "more" {
		t.Errorf("high_effort_output = %q, want more", rep.Facts["high_effort_output"])
	}
	if rep.Facts["temp_high_varies"] != "true" || rep.Facts["temp_high_distinct"] != "2/4" {
		t.Errorf("temp high facts = %q/%q, want true/2/4", rep.Facts["temp_high_varies"], rep.Facts["temp_high_distinct"])
	}
}

func TestSemanticTokens(t *testing.T) {
	tests := []struct {
		usage                   string
		output, reasoning       int
		hasOutput, hasReasoning bool
	}{
		{`{"completion_tokens":12,"completion_tokens_details":{"reasoning_tokens":8}}`, 12, 8, true, true},
		{`{"output_tokens":20,"output_tokens_details":{"reasoning_tokens":11}}`, 20, 11, true, true},
		{`{"output_tokens":9,"output_tokens_details":{"thinking_tokens":4}}`, 9, 4, true, true},
		{`{"output_tokens":9}`, 9, 0, true, false},
		{`{}`, 0, 0, false, false},
		{`bad`, 0, 0, false, false},
	}
	for _, tc := range tests {
		out, rs, hasOut, hasRs := semanticTokens(json.RawMessage(tc.usage))
		if out != tc.output || rs != tc.reasoning || hasOut != tc.hasOutput || hasRs != tc.hasReasoning {
			t.Errorf("semanticTokens(%s) = (%d,%d,%v,%v), want (%d,%d,%v,%v)",
				tc.usage, out, rs, hasOut, hasRs, tc.output, tc.reasoning, tc.hasOutput, tc.hasReasoning)
		}
	}
}
