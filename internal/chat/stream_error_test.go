package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamErrorEvent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"error":{"type":"server_error","message":"upstream failed"}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err == nil || !strings.Contains(err.Error(), "upstream failed") {
		t.Fatalf("error = %v, want upstream failed", err)
	}
	if res == nil || !strings.Contains(string(res.Exchange.Error), "server_error") {
		t.Errorf("exchange error = %s, want server_error object", res.Exchange.Error)
	}
}
