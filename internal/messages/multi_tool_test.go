package messages

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

func messagesToolUseEvents(blocks ...string) []string {
	evs := []string{`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`}
	for i, payload := range blocks {
		evs = append(evs, payload)
		_ = i
	}
	evs = append(evs,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	)
	return evs
}

func messagesToolStart(index int, id, name string) string {
	out, _ := jsonMarshal(map[string]any{
		"type": "content_block_start", "index": index,
		"content_block": map[string]any{"type": "tool_use", "id": id, "name": name, "input": map[string]any{}},
	})
	return out
}

func messagesToolDelta(index int, input string) string {
	out, _ := jsonMarshal(map[string]any{
		"type": "content_block_delta", "index": index,
		"delta": map[string]any{"type": "input_json_delta", "partial_json": input},
	})
	return out
}

func messagesToolStop(index int) string {
	out, _ := jsonMarshal(map[string]any{"type": "content_block_stop", "index": index})
	return out
}

func TestMultiToolUseClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(requests) == 1 {
			if len(req.Tools) != 1 || req.Tools[0].Name != "get_weather" {
				t.Errorf("request tools = %+v, want get_weather", req.Tools)
			}
			writeSSE(w, messagesToolUseEvents(
				messagesToolStart(0, "tu1", "get_weather"),
				messagesToolDelta(0, `{"location":"Shanghai"}`),
				messagesToolStop(0),
				messagesToolStart(1, "tu2", "get_weather"),
				messagesToolDelta(1, `{"location":"Beijing"}`),
				messagesToolStop(1),
			)...)
			return
		}
		if len(req.Messages) != 3 {
			t.Fatalf("closure messages = %d, want 3", len(req.Messages))
		}
		assistantBlocks, ok := req.Messages[1].Content.([]any)
		if !ok || len(assistantBlocks) != 2 {
			t.Fatalf("closure assistant content = %#v, want two tool_use blocks", req.Messages[1].Content)
		}
		userBlocks, ok := req.Messages[2].Content.([]any)
		if !ok || len(userBlocks) != 2 {
			t.Fatalf("closure user content = %#v, want two tool_result blocks", req.Messages[2].Content)
		}
		results := map[string]string{}
		for _, raw := range userBlocks {
			block := raw.(map[string]any)
			if block["type"] != "tool_result" {
				t.Errorf("user block = %v, want tool_result", block)
				continue
			}
			results[block["tool_use_id"].(string)] = block["content"].(string)
		}
		if results["tu1"] != cases.MultiToolReceiptShanghai || results["tu2"] != cases.MultiToolReceiptBeijing {
			t.Errorf("tool results = %v, want distinct receipts", results)
		}
		msgStream(w, cases.MultiToolReceiptShanghai+" "+cases.MultiToolReceiptBeijing)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&MultiToolCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 2 {
		t.Errorf("Exchanges = %d, want 2", len(res.Exchanges))
	}
}

func TestMultiToolUseClosurePlain(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			w.Write([]byte(`{"content":[{"type":"tool_use","id":"tu1","name":"get_weather","input":{"location":"Shanghai"}},{"type":"tool_use","id":"tu2","name":"get_weather","input":{"location":"Beijing"}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":5}}`))
			return
		}
		w.Write([]byte(`{"content":[{"type":"text","text":"` + cases.MultiToolReceiptShanghai + ` ` + cases.MultiToolReceiptBeijing + `"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`))
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&MultiToolCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if requests != 2 {
		t.Errorf("requests = %d, want 2", requests)
	}
}

func TestMultiToolUseClosureFailures(t *testing.T) {
	tests := []struct {
		name       string
		blocks     []string
		answer     string
		wantDetail string
	}{
		{
			name: "one call",
			blocks: []string{
				messagesToolStart(0, "tu1", "get_weather"),
				messagesToolDelta(0, `{"location":"Shanghai"}`),
				messagesToolStop(0),
			},
			answer:     "x",
			wantDetail: "expected exactly two tool_use blocks",
		},
		{
			name: "duplicate ids",
			blocks: []string{
				messagesToolStart(0, "tu1", "get_weather"),
				messagesToolDelta(0, `{"location":"Shanghai"}`),
				messagesToolStop(0),
				messagesToolStart(1, "tu1", "get_weather"),
				messagesToolDelta(1, `{"location":"Beijing"}`),
				messagesToolStop(1),
			},
			answer:     "x",
			wantDetail: "duplicate",
		},
		{
			name: "same location",
			blocks: []string{
				messagesToolStart(0, "tu1", "get_weather"),
				messagesToolDelta(0, `{"location":"Shanghai"}`),
				messagesToolStop(0),
				messagesToolStart(1, "tu2", "get_weather"),
				messagesToolDelta(1, `{"location":"Shanghai"}`),
				messagesToolStop(1),
			},
			answer:     "x",
			wantDetail: "locations",
		},
		{
			name: "missing receipt",
			blocks: []string{
				messagesToolStart(0, "tu1", "get_weather"),
				messagesToolDelta(0, `{"location":"Shanghai"}`),
				messagesToolStop(0),
				messagesToolStart(1, "tu2", "get_weather"),
				messagesToolDelta(1, `{"location":"Beijing"}`),
				messagesToolStop(1),
			},
			answer:     cases.MultiToolReceiptShanghai,
			wantDetail: "final answer",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, messagesToolUseEvents(tc.blocks...)...)
			}))
			defer server.Close()
			client := New(server.URL, "test-key", nil, true)
			res := (&MultiToolCase{client: client}).Run(context.Background(), "m")
			if res.Verdict != registry.VerdictFail {
				t.Fatalf("Verdict = %q, want FAIL (detail %s)", res.Verdict, res.Detail)
			}
			if !strings.Contains(res.Detail, tc.wantDetail) {
				t.Errorf("Detail = %q, want %q", res.Detail, tc.wantDetail)
			}
		})
	}
}
