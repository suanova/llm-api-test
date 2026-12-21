package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

func TestThinkingToolCallClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(requests) == 1 {
			if req.Thinking == nil || req.Thinking.Type != "enabled" {
				t.Errorf("request thinking = %+v, want enabled", req.Thinking)
			}
			writeSSE(w,
				`{"choices":[{"delta":{"reasoning_content":"think"}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
				"[DONE]",
			)
			return
		}
		if len(req.Messages) != 3 {
			t.Fatalf("closure messages = %d, want 3", len(req.Messages))
		}
		if req.Messages[1].ReasoningContent != "think" {
			t.Errorf("closure reasoning_content = %q, want think", req.Messages[1].ReasoningContent)
		}
		if req.Messages[2].Role != "tool" || req.Messages[2].ToolCallID != "c1" || req.Messages[2].Content != cases.ToolReceipt {
			t.Errorf("closure tool message = %+v", req.Messages[2])
		}
		chatStream(w, cases.ToolReceipt)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ThinkingToolCallCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 2 {
		t.Errorf("Exchanges = %d, want 2", len(res.Exchanges))
	}
}

func TestThinkingToolCallMissingReasoning(t *testing.T) {
	reqs := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs++
		writeChatToolCalls(w,
			`{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ThinkingToolCallCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictFail {
		t.Fatalf("Verdict = %q, want FAIL (detail %s)", res.Verdict, res.Detail)
	}
	if !strings.Contains(res.Detail, "reasoning_content") {
		t.Errorf("Detail = %q, want reasoning_content", res.Detail)
	}
	if reqs != 1 {
		t.Errorf("requests = %d, want 1", reqs)
	}
}
