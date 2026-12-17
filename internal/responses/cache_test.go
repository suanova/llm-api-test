package responses

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/cases"
)

func TestResponsesCacheSession(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		requests = append(requests, &req)
		turn := len(requests)
		if req.Stream {
			t.Errorf("turn %d: request.Stream = true, want false", turn)
		}
		if req.Instructions == nil || *req.Instructions != cases.CacheSystemPrompt {
			t.Errorf("turn %d: instructions mismatch", turn)
		}
		if len(req.Tools) != len(cases.CacheTools) {
			t.Errorf("turn %d: tools = %d, want %d", turn, len(req.Tools), len(cases.CacheTools))
		}
		var items []json.RawMessage
		b, _ := json.Marshal(req.Input)
		if err := json.Unmarshal(b, &items); err != nil {
			t.Errorf("turn %d: input is not an item array: %v", turn, err)
		}
		if want := 2*turn - 1; len(items) != want {
			t.Errorf("turn %d: %d input items, want %d", turn, len(items), want)
		}
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5000,"output_tokens":20}}`)
		} else {
			io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5030,"output_tokens":20,"input_tokens_details":{"cached_tokens":4970}}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 3, nil)
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	if turns[0].InputTokens != 5000 || turns[0].Cached != 0 || turns[0].HitObserved {
		t.Errorf("turn 1 = %+v, want input 5000 cached 0 HitObserved=false", turns[0])
	}
	if turns[1].InputTokens != 5030 || turns[1].Cached != 4970 || !turns[1].HitObserved || !turns[1].InputObserved {
		t.Errorf("turn 2 = %+v, want input 5030 cached 4970 observed", turns[1])
	}
}
