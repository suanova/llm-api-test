package chat

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
)

func TestTruncationStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxTokens == nil || *req.MaxTokens != cases.TruncationMaxTokens {
			t.Errorf("request max_tokens = %v, want %d", req.MaxTokens, cases.TruncationMaxTokens)
		}
		if len(req.Messages) == 0 || req.Messages[0].Content != cases.TruncationPrompt {
			t.Errorf("request messages = %+v, want truncation prompt", req.Messages)
		}
		writeSSE(w,
			`{"choices":[{"delta":{"content":"1 2 3"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"length"}]}`,
			`{"usage":{"prompt_tokens":10,"completion_tokens":32,"total_tokens":42}}`,
			"[DONE]")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&TruncationCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestTruncationPlain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Stream {
			t.Error("request.Stream = true, want false")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"1 2 3"},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":32,"total_tokens":42}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&TruncationCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestTruncationNotTruncated(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatStream(w, "1 2 3")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&TruncationCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail when finish_reason is not length")
	}
	if !strings.Contains(res.Detail, "finish_reason") {
		t.Errorf("detail = %q, want finish_reason", res.Detail)
	}
}
