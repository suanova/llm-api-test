package messages

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

func jsonMarshal(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func TestThinkingToolUseClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(requests) == 1 {
			if req.Thinking == nil || req.Thinking.Type != "enabled" {
				t.Errorf("request thinking = %+v, want enabled", req.Thinking)
			}
			writeSSE(w,
				`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"plan"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig1"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu1","name":"get_weather","input":{}}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"location\":\"Shanghai\"}"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
				`{"type":"message_stop"}`,
			)
			return
		}
		if len(req.Messages) != 3 {
			t.Fatalf("closure messages = %d, want 3", len(req.Messages))
		}
		assistantBlocks, ok := req.Messages[1].Content.([]any)
		if !ok {
			t.Fatalf("assistant content = %#v, want block list", req.Messages[1].Content)
		}
		sawThinking, sawToolUse := false, false
		for _, raw := range assistantBlocks {
			block, _ := raw.(map[string]any)
			switch block["type"] {
			case "thinking":
				if block["thinking"] == "plan" && block["signature"] == "sig1" {
					sawThinking = true
				}
			case "tool_use":
				if block["id"] == "tu1" {
					sawToolUse = true
				}
			}
		}
		if !sawThinking || !sawToolUse {
			t.Errorf("assistant blocks = %#v, want thinking and tool_use", assistantBlocks)
		}
		msgStream(w, cases.ToolReceipt)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ThinkingToolUseCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 2 {
		t.Errorf("Exchanges = %d, want 2", len(res.Exchanges))
	}
}

func TestThinkingToolUseMissingThinking(t *testing.T) {
	reqs := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs++
		writeSSE(w, messagesToolUseEvents(
			messagesToolStart(0, "tu1", "get_weather"),
			messagesToolDelta(0, `{"location":"Shanghai"}`),
			messagesToolStop(0),
		)...)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ThinkingToolUseCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictFail {
		t.Fatalf("Verdict = %q, want FAIL (detail %s)", res.Verdict, res.Detail)
	}
	if !strings.Contains(res.Detail, "thinking block") {
		t.Errorf("Detail = %q, want thinking block", res.Detail)
	}
	if reqs != 1 {
		t.Errorf("requests = %d, want 1", reqs)
	}
}
