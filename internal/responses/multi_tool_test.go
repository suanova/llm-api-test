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

const (
	responseCallShanghai = `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}`
	responseCallBeijing  = `{"type":"function_call","id":"fc_2","call_id":"call_2","name":"get_weather","arguments":"{\"location\":\"Beijing\"}"}`
)

func TestMultiToolClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(requests) == 1 {
			if len(req.Tools) != 1 || req.Tools[0].Name != "get_weather" {
				t.Errorf("request tools = %+v, want get_weather", req.Tools)
			}
			writeSSE(w,
				`{"type":"response.output_item.done","item":`+responseCallShanghai+`}`,
				`{"type":"response.output_item.done","item":`+responseCallBeijing+`}`,
				`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
				"[DONE]",
			)
			return
		}
		items, ok := req.Input.([]any)
		if !ok || len(items) != 5 {
			t.Fatalf("closure input = %#v, want 5 items", req.Input)
		}
		user := items[0].(map[string]any)
		if user["role"] != "user" || user["content"] != cases.MultiToolPrompt {
			t.Errorf("first item = %v, want user multi-tool prompt", user)
		}
		outputs := map[string]string{}
		for _, raw := range items[3:] {
			it := raw.(map[string]any)
			if it["type"] != "function_call_output" {
				t.Errorf("tail item = %v, want function_call_output", it)
				continue
			}
			outputs[it["call_id"].(string)] = it["output"].(string)
		}
		if outputs["call_1"] != cases.MultiToolReceiptShanghai || outputs["call_2"] != cases.MultiToolReceiptBeijing {
			t.Errorf("outputs = %v, want distinct receipts", outputs)
		}
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"`+cases.MultiToolReceiptShanghai+` `+cases.MultiToolReceiptBeijing+`"}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
			"[DONE]",
		)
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
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 {
			w.Write([]byte(`{"output":[` + responseCallShanghai + `,` + responseCallBeijing + `],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`))
			return
		}
		w.Write([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"` + cases.MultiToolReceiptShanghai + ` ` + cases.MultiToolReceiptBeijing + `"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`))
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

func TestMultiToolClosureFailures(t *testing.T) {
	tests := []struct {
		name       string
		calls      []string
		answer     string
		wantDetail string
	}{
		{"one call", []string{responseCallShanghai}, "x", "expected exactly two function calls"},
		{"duplicate ids", []string{responseCallShanghai, `{"type":"function_call","id":"fc_2","call_id":"call_1","name":"get_weather","arguments":"{\"location\":\"Beijing\"}"}`}, "x", "duplicate"},
		{"same location", []string{responseCallShanghai, `{"type":"function_call","id":"fc_2","call_id":"call_2","name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}`}, "x", "locations"},
		{"missing receipt", []string{responseCallShanghai, responseCallBeijing}, cases.MultiToolReceiptBeijing, "final answer"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reqs := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs++
				if reqs == 1 {
					evs := []string{}
					for _, c := range tc.calls {
						evs = append(evs, `{"type":"response.output_item.done","item":`+c+`}`)
					}
					evs = append(evs,
						`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
						"[DONE]",
					)
					writeSSE(w, evs...)
					return
				}
				writeSSE(w,
					`{"type":"response.output_text.delta","delta":"`+tc.answer+`"}`,
					`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
					"[DONE]",
				)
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
