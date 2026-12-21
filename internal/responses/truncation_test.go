package responses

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
		if req.MaxOutputTokens == nil || *req.MaxOutputTokens != cases.TruncationMaxTokens {
			t.Errorf("request max_output_tokens = %v, want %d", req.MaxOutputTokens, cases.TruncationMaxTokens)
		}
		if req.Input != cases.TruncationPrompt {
			t.Errorf("request input = %#v, want truncation prompt", req.Input)
		}
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"1 2 3"}`,
			`{"type":"response.incomplete","response":{"status":"incomplete","usage":{"input_tokens":10,"output_tokens":32}}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&TruncationCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 1 || !strings.Contains(res.Exchanges[0].Terminal, "response.incomplete") {
		t.Errorf("exchange terminal = %q, want response.incomplete", res.Exchanges[0].Terminal)
	}
}

func TestTruncationPlain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Stream {
			t.Error("request.Stream = true, want false")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"1 2 3"}]}],"status":"incomplete","usage":{"input_tokens":10,"output_tokens":32}}`)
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
		respStream(w, "1 2 3")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&TruncationCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail when status is not incomplete")
	}
	if !strings.Contains(res.Detail, "finish") {
		t.Errorf("detail = %q, want finish", res.Detail)
	}
}
