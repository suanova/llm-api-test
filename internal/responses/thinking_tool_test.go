package responses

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
			if req.Reasoning == nil || req.Reasoning.Effort != "high" {
				t.Errorf("request reasoning = %+v, want effort high", req.Reasoning)
			}
			writeSSE(w,
				`{"type":"response.output_item.done","item":{"type":"reasoning","content":[{"type":"reasoning_text","text":"plan"}]}}`,
				`{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","call_id":"call_9","name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
				`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
				"[DONE]",
			)
			return
		}
		items, ok := req.Input.([]any)
		if !ok || len(items) != 4 {
			t.Fatalf("closure input = %#v, want 4 items", req.Input)
		}
		sawReasoning := false
		for _, raw := range items {
			if it, _ := raw.(map[string]any); it["type"] == "reasoning" {
				sawReasoning = true
			}
		}
		if !sawReasoning {
			t.Errorf("closure input = %#v, want reasoning item", items)
		}
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"`+cases.ToolReceipt+`"}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
			"[DONE]",
		)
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
		writeSSE(w,
			`{"type":"response.output_item.done","item":`+responseCallShanghai+`}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ThinkingToolCallCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictFail {
		t.Fatalf("Verdict = %q, want FAIL (detail %s)", res.Verdict, res.Detail)
	}
	if !strings.Contains(res.Detail, "reasoning item") {
		t.Errorf("Detail = %q, want reasoning item", res.Detail)
	}
	if reqs != 1 {
		t.Errorf("requests = %d, want 1", reqs)
	}
}
