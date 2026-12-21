package messages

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
		if req.MaxTokens != cases.TruncationMaxTokens {
			t.Errorf("request max_tokens = %d, want %d", req.MaxTokens, cases.TruncationMaxTokens)
		}
		if len(req.Messages) == 0 || req.Messages[0].Content != cases.TruncationPrompt {
			t.Errorf("request messages = %+v, want truncation prompt", req.Messages)
		}
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"1 2 3"}}`,
			`{"type":"content_block_stop"}`,
			`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":32}}`,
			`{"type":"message_stop"}`)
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
		io.WriteString(w, `{"content":[{"type":"text","text":"1 2 3"}],"stop_reason":"max_tokens","usage":{"input_tokens":10,"output_tokens":32}}`)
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
		msgStream(w, "1 2 3")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&TruncationCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail when stop_reason is not max_tokens")
	}
	if !strings.Contains(res.Detail, "stop_reason") {
		t.Errorf("detail = %q, want stop_reason", res.Detail)
	}
}
