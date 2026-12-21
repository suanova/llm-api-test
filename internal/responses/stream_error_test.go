package responses

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamErrorEvent(t *testing.T) {
	tests := []struct {
		name string
		ev   string
	}{
		{
			"top-level code and message",
			`{"type":"error","code":"server_error","message":"upstream failed"}`,
		},
		{
			"nested error object",
			`{"type":"error","error":{"type":"server_error","message":"upstream failed"}}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, tc.ev)
			}))
			defer server.Close()

			client := New(server.URL, "test-key", nil, true)
			_, err := client.Send(context.Background(), &Request{Model: "m", Input: "hi"})
			if err == nil || !strings.Contains(err.Error(), "upstream failed") {
				t.Fatalf("error = %v, want upstream failed", err)
			}
		})
	}
}
