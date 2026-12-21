package responses

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/registry"
)

func TestGateRequestShapeAndMetrics(t *testing.T) {
	var req Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			return
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"a"}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":5400,"output_tokens":1000,"input_tokens_details":{"cached_tokens":5300}}}}`,
		)
	}))
	defer server.Close()

	bc := &BenchmarkCase{client: New(server.URL, "test-key", nil, true), maxTokens: 1000, reasoningEffort: "none"}
	m := bc.RunGate(context.Background(), "m", registry.GatePrompt{Prefix: "PRE", Suffix: "SUF"})
	if m.Err != nil {
		t.Fatalf("RunGate error: %v", m.Err)
	}
	if req.Model != "m" || req.Input != "PRE\nSUF" {
		t.Errorf("request model/input = %q/%v, want m and PRE\\nSUF", req.Model, req.Input)
	}
	if !req.Stream || req.MaxOutputTokens == nil || *req.MaxOutputTokens != 1000 {
		t.Errorf("stream/max_output_tokens = %v/%v, want true/1000", req.Stream, req.MaxOutputTokens)
	}
	if req.Reasoning == nil || req.Reasoning.Effort != "none" {
		t.Errorf("reasoning = %+v, want effort none", req.Reasoning)
	}
	if !m.Terminal || !m.HitObserved || !m.InputObserved {
		t.Errorf("metrics terminal/hit/input = %v/%v/%v, want true/true/true", m.Terminal, m.HitObserved, m.InputObserved)
	}
	if m.CachedTokens != 5300 || m.PromptTokens != 5400 || m.CompletionTokens != 1000 {
		t.Errorf("tokens cached/prompt/completion = %d/%d/%d, want 5300/5400/1000", m.CachedTokens, m.PromptTokens, m.CompletionTokens)
	}
	if m.TTFT <= 0 {
		t.Error("TTFT not recorded")
	}
}

// response.incomplete is a terminal state (e.g. a long turn capped by
// max_output_tokens), and it carries the usage needed by the gate stats.
func TestGateIncompleteTerminalUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"a"}`,
			`{"type":"response.incomplete","response":{"status":"incomplete","usage":{"input_tokens":5400,"output_tokens":1000,"input_tokens_details":{"cached_tokens":5300}}}}`,
		)
	}))
	defer server.Close()

	bc := &BenchmarkCase{client: New(server.URL, "test-key", nil, true), maxTokens: 1000}
	m := bc.RunGate(context.Background(), "m", registry.GatePrompt{Prefix: "PRE", Suffix: "SUF"})
	if m.Err != nil {
		t.Fatalf("RunGate error: %v", m.Err)
	}
	if !m.Terminal {
		t.Error("Terminal = false for response.incomplete, want true")
	}
	if !m.HitObserved || !m.InputObserved || m.CachedTokens != 5300 {
		t.Errorf("cache observed/cached = %v/%v/%d, want true/true/5300", m.HitObserved, m.InputObserved, m.CachedTokens)
	}
	if m.PromptTokens != 5400 || m.CompletionTokens != 1000 {
		t.Errorf("prompt/completion tokens = %d/%d, want 5400/1000", m.PromptTokens, m.CompletionTokens)
	}
}

func TestGateObservedFlagsMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"a"}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":5400,"output_tokens":1000}}}`,
		)
	}))
	defer server.Close()

	bc := &BenchmarkCase{client: New(server.URL, "test-key", nil, true), maxTokens: 1000}
	m := bc.RunGate(context.Background(), "m", registry.GatePrompt{Prefix: "PRE", Suffix: "SUF"})
	if m.Err != nil {
		t.Fatalf("RunGate error: %v", m.Err)
	}
	if !m.Terminal || !m.InputObserved {
		t.Errorf("terminal/input_observed = %v/%v, want true/true", m.Terminal, m.InputObserved)
	}
	if m.HitObserved || m.CachedTokens != 0 {
		t.Errorf("hit_observed/cached = %v/%d, want false/0", m.HitObserved, m.CachedTokens)
	}
}
