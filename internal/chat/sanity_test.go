package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSanityRun(t *testing.T) {
	var raw map[string]json.RawMessage
	var req Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Errorf("decode request map: %v", err)
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"9235"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":1,"total_tokens":13}}`)
	}))
	defer server.Close()

	sc := &SanityCase{client: New(server.URL, "test-key", nil, false), maxTokens: 2048, reasoningEffort: "none"}
	res := sc.RunSanity(context.Background(), "m", "Compute 248*37+59.")
	if res.Err != nil {
		t.Fatalf("RunSanity error: %v", res.Err)
	}
	if req.Model != "m" || len(req.Messages) != 1 || req.Messages[0].Content != "Compute 248*37+59." {
		t.Errorf("request = %+v", req)
	}
	if req.MaxTokens == nil || *req.MaxTokens != 2048 {
		t.Errorf("max_tokens = %v, want 2048", req.MaxTokens)
	}
	if _, ok := raw["max_completion_tokens"]; ok {
		t.Error("sanity request sent max_completion_tokens; want max_tokens")
	}
	if req.ReasoningEffort != "none" {
		t.Errorf("reasoning_effort = %q, want none", req.ReasoningEffort)
	}
	if _, ok := raw["stream"]; ok {
		t.Error("sanity request sent stream; want non-streamed")
	}
	if res.Content != "9235" {
		t.Errorf("content = %q, want 9235", res.Content)
	}
	if res.Exchange.HTTPStatus != 200 || res.Exchange.Finish != "stop" || res.Exchange.Raw == "" || len(res.Exchange.Usage) == 0 {
		t.Errorf("exchange = %+v, want status 200, finish stop, raw and usage", res.Exchange)
	}
}

func TestSanityRunHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"bad request"}}`)
	}))
	defer server.Close()

	sc := &SanityCase{client: New(server.URL, "test-key", nil, false), maxTokens: 2048}
	res := sc.RunSanity(context.Background(), "m", "p")
	if res.Err == nil {
		t.Fatal("RunSanity error = nil, want HTTP error")
	}
	if res.Exchange.HTTPStatus != 400 || len(res.Exchange.Error) == 0 {
		t.Errorf("exchange = %+v, want status 400 with error body", res.Exchange)
	}
}
