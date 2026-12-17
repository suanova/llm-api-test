package responses

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/registry"
)

func runResponsesStreamUsage(t *testing.T, stream bool, events []string, body string) *registry.CompatResult {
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

func TestResponsesStreamUsagePass(t *testing.T) {
	res := runResponsesStreamUsage(t, true, []string{
		`{"type":"response.output_text.delta","delta":"pong"}`,
		`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
	}, "")
	if res.Verdict != registry.VerdictPass {
		t.Fatalf("Verdict = %q, want PASS (detail %s)", res.Verdict, res.Detail)
	}
}

func TestResponsesStreamUsagePassPlain(t *testing.T) {
	res := runResponsesStreamUsage(t, false, nil,
		`{"output":[{"type":"message","content":[{"type":"output_text","text":"pong"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
	if res.Verdict != registry.VerdictPass {
		t.Fatalf("Verdict = %q, want PASS (detail %s)", res.Verdict, res.Detail)
	}
}

func TestResponsesStreamUsageMissingMarker(t *testing.T) {
	res := runResponsesStreamUsage(t, true, []string{
		`{"type":"response.output_text.delta","delta":"pong"}`,
	}, "")
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "no completion marker") {
		t.Errorf("res = %+v, want FAIL no completion marker", res)
	}
}

func TestResponsesStreamUsageMissingUsage(t *testing.T) {
	res := runResponsesStreamUsage(t, true, []string{
		`{"type":"response.output_text.delta","delta":"pong"}`,
		`{"type":"response.completed","response":{"status":"completed"}}`,
	}, "")
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "usage missing") {
		t.Errorf("res = %+v, want FAIL usage missing", res)
	}
}
