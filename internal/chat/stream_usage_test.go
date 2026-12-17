package chat

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/registry"
)

func runChatStreamUsage(t *testing.T, stream bool, events []string, body string) *registry.CompatResult {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stream {
			writeSSE(w, events...)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, stream)
	return (&StreamUsageCase{client: client}).Run(context.Background(), "m")
}

func TestChatStreamUsagePass(t *testing.T) {
	res := runChatStreamUsage(t, true, []string{
		`{"choices":[{"delta":{"content":"pong"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		"[DONE]",
	}, "")
	if res.Verdict != registry.VerdictPass {
		t.Fatalf("Verdict = %q, want PASS (detail %s)", res.Verdict, res.Detail)
	}
	if !strings.Contains(res.Detail, "completion marker") {
		t.Errorf("Detail = %q, want completion marker mention", res.Detail)
	}
}

func TestChatStreamUsagePassPlain(t *testing.T) {
	res := runChatStreamUsage(t, false, nil,
		`{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	if res.Verdict != registry.VerdictPass {
		t.Fatalf("Verdict = %q, want PASS (detail %s)", res.Verdict, res.Detail)
	}
}

func TestChatStreamUsageMissingMarker(t *testing.T) {
	res := runChatStreamUsage(t, true, []string{
		`{"choices":[{"delta":{"content":"pong"}}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
	}, "")
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "no completion marker") {
		t.Errorf("res = %+v, want FAIL no completion marker", res)
	}
}

func TestChatStreamUsageMissingUsage(t *testing.T) {
	res := runChatStreamUsage(t, true, []string{
		`{"choices":[{"delta":{"content":"pong"}}]}`,
		"[DONE]",
	}, "")
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "usage missing") {
		t.Errorf("res = %+v, want FAIL usage missing", res)
	}
}

func TestChatStreamUsageSumMismatch(t *testing.T) {
	res := runChatStreamUsage(t, true, []string{
		`{"choices":[{"delta":{"content":"pong"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":99}}`,
		"[DONE]",
	}, "")
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "total_tokens") {
		t.Errorf("res = %+v, want FAIL mentioning total_tokens", res)
	}
}
