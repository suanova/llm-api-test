package chat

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
	var raw map[string]json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			return
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		writeSSE(w,
			`{"choices":[{"delta":{"content":"a"}}]}`,
			`{"usage":{"prompt_tokens":5400,"completion_tokens":1000,"prompt_tokens_details":{"cached_tokens":5300}}}`,
			`{"choices":[{"delta":{},"finish_reason":"length"}]}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	bc := &BenchmarkCase{client: New(server.URL, "test-key", nil, true), maxTokens: 1000, reasoningEffort: "none"}
	m := bc.RunGate(context.Background(), "m", registry.GatePrompt{Prefix: "PRE", Suffix: "SUF"})
	if m.Err != nil {
		t.Fatalf("RunGate error: %v", m.Err)
	}
	if _, ok := raw["max_completion_tokens"]; ok {
		t.Error("gate request sent max_completion_tokens; want max_tokens")
	}
	var req struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		MaxTokens       int    `json:"max_tokens"`
		Stream          bool   `json:"stream"`
		ReasoningEffort string `json:"reasoning_effort"`
		StreamOptions   *struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	rawBody, _ := json.Marshal(raw)
	if err := json.Unmarshal(rawBody, &req); err != nil {
		t.Fatalf("re-decode request: %v", err)
	}
	if req.Model != "m" || len(req.Messages) != 1 || req.Messages[0].Content != "PRE\nSUF" {
		t.Errorf("request model/messages = %q/%+v, want m and PRE\\nSUF", req.Model, req.Messages)
	}
	if req.MaxTokens != 1000 {
		t.Errorf("max_tokens = %d, want 1000", req.MaxTokens)
	}
	if !req.Stream || req.StreamOptions == nil || !req.StreamOptions.IncludeUsage {
		t.Errorf("stream/stream_options = %v/%+v, want streamed with include_usage", req.Stream, req.StreamOptions)
	}
	if req.ReasoningEffort != "none" {
		t.Errorf("reasoning_effort = %q, want none", req.ReasoningEffort)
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

func TestGateObservedFlagsMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"content":"a"}}]}`,
			`{"usage":{"prompt_tokens":5400,"completion_tokens":1000}}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			"[DONE]",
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

func TestGateTerminalMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"choices":[{"delta":{"content":"a"}}]}`)
	}))
	defer server.Close()

	bc := &BenchmarkCase{client: New(server.URL, "test-key", nil, true), maxTokens: 1000}
	m := bc.RunGate(context.Background(), "m", registry.GatePrompt{Prefix: "PRE", Suffix: "SUF"})
	if m.Terminal {
		t.Error("Terminal = true for a stream that ended without finish_reason or [DONE]")
	}
	if m.TTFT <= 0 {
		t.Error("TTFT not recorded for the partial stream")
	}
}
