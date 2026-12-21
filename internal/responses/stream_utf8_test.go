package responses

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStreamUTF8Split(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flush, _ := w.(http.Flusher)
		content := "你好，世界"
		delta, err := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": content})
		if err != nil {
			t.Fatal(err)
		}
		frame := []byte("data: " + string(delta) + "\n\n" +
			`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}` + "\n\n")
		cut := bytes.Index(frame, []byte("你")) + 1
		w.Write(frame[:cut])
		flush.Flush()
		w.Write(frame[cut:])
		flush.Flush()
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{Model: "m", Input: "hi"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Content != "你好，世界" {
		t.Errorf("Content = %q, want 你好，世界", res.Content)
	}
}
