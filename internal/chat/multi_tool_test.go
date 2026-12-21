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

func writeChatToolCalls(w http.ResponseWriter, calls ...string) {
	evs := make([]string, 0, len(calls)+3)
	for _, c := range calls {
		evs = append(evs, `{"choices":[{"delta":{"tool_calls":[`+c+`]}}]}`)
	}
	evs = append(evs,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		"[DONE]",
	)
	writeSSE(w, evs...)
}

func TestMultiToolClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(requests) == 1 {
			if len(req.Tools) != 1 || req.Tools[0].Function.Name != "get_weather" {
				t.Errorf("request tools = %+v, want get_weather", req.Tools)
			}
			if len(req.Messages) != 1 || req.Messages[0].Content != cases.MultiToolPrompt {
				t.Errorf("initial messages = %+v, want multi-tool prompt", req.Messages)
			}
			writeChatToolCalls(w,
				`{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
				`{"index":1,"id":"c2","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Beijing\"}"}}`,
			)
			return
		}
		if len(req.Messages) != 4 {
			t.Fatalf("closure messages = %d, want 4", len(req.Messages))
		}
		assistant := req.Messages[1]
		if assistant.Role != "assistant" || len(assistant.ToolCalls) != 2 {
			t.Fatalf("closure assistant = %+v, want two tool calls", assistant)
		}
		if assistant.ToolCalls[0].ID != "c1" || assistant.ToolCalls[1].ID != "c2" {
			t.Errorf("assistant tool call ids = %q/%q, want c1/c2", assistant.ToolCalls[0].ID, assistant.ToolCalls[1].ID)
		}
		tool1, tool2 := req.Messages[2], req.Messages[3]
		if tool1.Role != "tool" || tool1.ToolCallID != "c1" || tool1.Content != cases.MultiToolReceiptShanghai {
			t.Errorf("tool message 1 = %+v, want c1 with Shanghai receipt", tool1)
		}
		if tool2.Role != "tool" || tool2.ToolCallID != "c2" || tool2.Content != cases.MultiToolReceiptBeijing {
			t.Errorf("tool message 2 = %+v, want c2 with Beijing receipt", tool2)
		}
		chatStream(w, cases.MultiToolReceiptShanghai+" "+cases.MultiToolReceiptBeijing)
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

func TestMultiToolClosurePlain(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		w.Header().Set("Content-Type", "application/json")
		if len(requests) == 1 {
			w.Write([]byte(`{"choices":[{"message":{"tool_calls":[` +
				`{"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}},` +
				`{"id":"c2","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Beijing\"}"}}` +
				`]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
			return
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"` + cases.MultiToolReceiptShanghai + ` ` + cases.MultiToolReceiptBeijing + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&MultiToolCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(requests) != 2 {
		t.Errorf("requests = %d, want 2", len(requests))
	}
}

func TestMultiToolClosureFailures(t *testing.T) {
	tests := []struct {
		name       string
		calls      []string
		answer     string
		wantReqs   int
		wantDetail string
	}{
		{
			name:       "one call",
			calls:      []string{`{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`},
			answer:     "x",
			wantReqs:   1,
			wantDetail: "expected exactly two tool calls",
		},
		{
			name: "duplicate ids",
			calls: []string{
				`{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
				`{"index":1,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Beijing\"}"}}`,
			},
			answer:     "x",
			wantReqs:   1,
			wantDetail: "duplicate",
		},
		{
			name: "same location",
			calls: []string{
				`{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
				`{"index":1,"id":"c2","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
			},
			answer:     "x",
			wantReqs:   1,
			wantDetail: "locations",
		},
		{
			name: "missing receipt in answer",
			calls: []string{
				`{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
				`{"index":1,"id":"c2","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Beijing\"}"}}`,
			},
			answer:     cases.MultiToolReceiptShanghai,
			wantReqs:   2,
			wantDetail: "final answer",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reqs := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs++
				if reqs == 1 {
					writeChatToolCalls(w, tc.calls...)
					return
				}
				chatStream(w, tc.answer)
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
			if reqs != tc.wantReqs {
				t.Errorf("requests = %d, want %d", reqs, tc.wantReqs)
			}
		})
	}
}
