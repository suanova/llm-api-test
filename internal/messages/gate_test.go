package messages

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
			`{"type":"message_start","message":{"usage":{"input_tokens":5400,"output_tokens":0,"cache_read_input_tokens":5300,"cache_creation_input_tokens":12}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":1000}}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()

	bc := &BenchmarkCase{client: New(server.URL, "test-key", nil, true), maxTokens: 1000, reasoningEffort: "none"}
	m := bc.RunGate(context.Background(), "m", registry.GatePrompt{Prefix: "PRE", Suffix: "SUF"})
	if m.Err != nil {
		t.Fatalf("RunGate error: %v", m.Err)
	}
	var req struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		Stream    bool   `json:"stream"`
		System    []struct {
			Type         string        `json:"type"`
			Text         string        `json:"text"`
			CacheControl *CacheControl `json:"cache_control"`
		} `json:"system"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Thinking *Thinking `json:"thinking"`
	}
	rawBody, _ := json.Marshal(raw)
	if err := json.Unmarshal(rawBody, &req); err != nil {
		t.Fatalf("re-decode request: %v", err)
	}
	if len(req.System) != 1 || req.System[0].Text != "PRE" || req.System[0].CacheControl == nil || req.System[0].CacheControl.Type != "ephemeral" {
		t.Errorf("system = %+v, want cached ephemeral block with PRE", req.System)
	}
	if len(req.Messages) != 1 || req.Messages[0].Content != "SUF" {
		t.Errorf("messages = %+v, want one user message SUF", req.Messages)
	}
	if req.MaxTokens != 1000 || !req.Stream {
		t.Errorf("max_tokens/stream = %d/%v, want 1000/true", req.MaxTokens, req.Stream)
	}
	if req.Thinking == nil || req.Thinking.Type != "disabled" {
		t.Errorf("thinking = %+v, want disabled", req.Thinking)
	}
	if !m.Terminal || !m.HitObserved || !m.InputObserved {
		t.Errorf("metrics terminal/hit/input = %v/%v/%v, want true/true/true", m.Terminal, m.HitObserved, m.InputObserved)
	}
	if m.CachedTokens != 5300 || m.CacheWriteTokens != 12 {
		t.Errorf("cache read/write = %d/%d, want 5300/12", m.CachedTokens, m.CacheWriteTokens)
	}
	if m.PromptTokens != 5400 || m.CompletionTokens != 1000 {
		t.Errorf("prompt/completion tokens = %d/%d, want 5400/1000", m.PromptTokens, m.CompletionTokens)
	}
	if m.TTFT <= 0 {
		t.Error("TTFT not recorded")
	}
}

func TestGateObservedFlagsMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":5400,"output_tokens":0}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1000}}`,
			`{"type":"message_stop"}`,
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
