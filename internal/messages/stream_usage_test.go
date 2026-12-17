package messages

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/registry"
)

func runMessagesStreamUsage(t *testing.T, stream bool, events []string, body string) *registry.CompatResult {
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

func TestMessagesStreamUsagePass(t *testing.T) {
	res := runMessagesStreamUsage(t, true, []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	}, "")
	if res.Verdict != registry.VerdictPass {
		t.Fatalf("Verdict = %q, want PASS (detail %s)", res.Verdict, res.Detail)
	}
}

func TestMessagesStreamUsagePassPlain(t *testing.T) {
	res := runMessagesStreamUsage(t, false, nil,
		`{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	if res.Verdict != registry.VerdictPass {
		t.Fatalf("Verdict = %q, want PASS (detail %s)", res.Verdict, res.Detail)
	}
}

func TestMessagesStreamUsageMissingMarker(t *testing.T) {
	res := runMessagesStreamUsage(t, true, []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
		`{"type":"content_block_stop","index":0}`,
	}, "")
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "no completion marker") {
		t.Errorf("res = %+v, want FAIL no completion marker", res)
	}
}

func TestMessagesStreamUsageMissingUsage(t *testing.T) {
	res := runMessagesStreamUsage(t, true, []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_stop"}`,
	}, "")
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "usage missing") {
		t.Errorf("res = %+v, want FAIL usage missing", res)
	}
}
