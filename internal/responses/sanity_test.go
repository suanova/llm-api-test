package responses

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
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"9235"}]}],"status":"completed","usage":{"input_tokens":12,"output_tokens":1}}`)
	}))
	defer server.Close()

	sc := &SanityCase{client: New(server.URL, "test-key", nil, false), maxTokens: 2048, reasoningEffort: "none"}
	res := sc.RunSanity(context.Background(), "m", "Compute 248*37+59.")
	if res.Err != nil {
		t.Fatalf("RunSanity error: %v", res.Err)
	}
	if req.Model != "m" || req.Input != "Compute 248*37+59." {
		t.Errorf("request model/input = %q/%v", req.Model, req.Input)
	}
	if req.MaxOutputTokens == nil || *req.MaxOutputTokens != 2048 {
		t.Errorf("max_output_tokens = %v, want 2048", req.MaxOutputTokens)
	}
	if req.Reasoning == nil || req.Reasoning.Effort != "none" {
		t.Errorf("reasoning = %+v, want effort none", req.Reasoning)
	}
	if _, ok := raw["stream"]; ok {
		t.Error("sanity request sent stream; want non-streamed")
	}
	if res.Content != "9235" {
		t.Errorf("content = %q, want 9235", res.Content)
	}
	if res.Exchange.HTTPStatus != 200 || res.Exchange.Raw == "" || len(res.Exchange.Usage) == 0 {
		t.Errorf("exchange = %+v, want status 200, raw and usage", res.Exchange)
	}
}

func TestSanityRunHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"rate limited"}}`)
	}))
	defer server.Close()

	sc := &SanityCase{client: New(server.URL, "test-key", nil, false), maxTokens: 2048}
	res := sc.RunSanity(context.Background(), "m", "p")
	if res.Err == nil {
		t.Fatal("RunSanity error = nil, want HTTP error")
	}
	if res.Exchange.HTTPStatus != 429 || len(res.Exchange.Error) == 0 {
		t.Errorf("exchange = %+v, want status 429 with error body", res.Exchange)
	}
}
