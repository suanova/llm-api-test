package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/config"
	"llm-api-test/internal/registry"
)

func TestCacheSession(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		requests = append(requests, &req)
		turn := len(requests)

		if req.Stream {
			t.Errorf("turn %d: request.Stream = true, want false (cache sessions are non-streamed)", turn)
		}
		// System message first, carrying the stable prompt.
		if len(req.Messages) < 2 || req.Messages[0].Role != "system" {
			t.Errorf("turn %d: messages[0] = %+v, want system message first", turn, req.Messages[0])
		}
		if req.Messages[0].Content != cases.CacheSystemPrompt {
			t.Errorf("turn %d: system content mismatch", turn)
		}
		// Tools present in the prefix.
		if len(req.Tools) == 0 {
			t.Errorf("turn %d: no tools", turn)
		}
		// History grows: turn n has 2n messages (system + 2n-1 exchanges).
		if want := 2 * turn; len(req.Messages) != want {
			t.Errorf("turn %d: %d messages, want %d", turn, len(req.Messages), want)
		}

		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5000,"completion_tokens":20}}`)
		} else {
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5030,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":4970}}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 3, nil)
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	if turns[0].Cached != 0 || turns[0].CacheWrite != 0 || turns[0].InputTokens != 5000 {
		t.Errorf("turn 1 = %+v, want cached=0 written=0 input=5000", turns[0])
	}
	if turns[1].Cached != 4970 || turns[1].CacheWrite != 0 || turns[1].InputTokens != 5030 {
		t.Errorf("turn 2 = %+v, want cached=4970 written=0 input=5030", turns[1])
	}
	for i, tr := range turns {
		if tr.Err != nil {
			t.Errorf("turn %d: unexpected error: %v", i+1, tr.Err)
		}
		if tr.Total <= 0 {
			t.Errorf("turn %d: Total not recorded", i+1)
		}
	}
}

// TestCacheSessionDeepSeekUsage covers providers that report
// prompt_cache_hit_tokens instead of prompt_tokens_details (DeepSeek style).
func TestCacheSessionDeepSeekUsage(t *testing.T) {
	turn := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5000,"completion_tokens":20,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":5000}}`)
		} else {
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5030,"completion_tokens":20,"prompt_cache_hit_tokens":4970,"prompt_cache_miss_tokens":60}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 2, nil)
	if turns[0].Cached != 0 {
		t.Errorf("turn 1 cached = %d, want 0", turns[0].Cached)
	}
	if turns[1].Cached != 4970 {
		t.Errorf("turn 2 cached = %d, want 4970 (DeepSeek-style fallback)", turns[1].Cached)
	}
}

func TestCacheSessionAbortsOnError(t *testing.T) {
	n := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 2 {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"nope"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5000,"completion_tokens":20}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 4, nil)
	if len(turns) != 2 {
		t.Fatalf("got %d turns, want 2 (aborted at turn 2)", len(turns))
	}
	if turns[1].Err == nil {
		t.Error("turn 2: want error, got nil")
	}
}

func TestCacheSessionPresenceFlags(t *testing.T) {
	turns := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turns++
		w.Header().Set("Content-Type", "application/json")
		switch turns {
		case 1: // zero value present: observed
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5000,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":0}}}`)
		case 2: // hit field absent: missing
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5030,"completion_tokens":20}}`)
		default: // DeepSeek-style zero present: observed
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5060,"completion_tokens":20,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":5060}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	got := (&CacheCase{client: client}).RunSession(context.Background(), "m", 3, nil)
	if len(got) != 3 {
		t.Fatalf("got %d turns, want 3", len(got))
	}
	if !got[0].HitObserved || got[0].Cached != 0 || got[0].InputTokens != 5000 || !got[0].InputObserved {
		t.Errorf("turn 1 = %+v, want observed zero hit with input 5000", got[0])
	}
	if got[1].HitObserved || got[1].InputObserved != true {
		t.Errorf("turn 2 = %+v, want HitObserved=false InputObserved=true", got[1])
	}
	if !got[2].HitObserved {
		t.Errorf("turn 3 = %+v, want DeepSeek-style zero field observed", got[2])
	}
}

func TestCacheSessionNullHitFieldMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5000,"completion_tokens":20,"prompt_cache_hit_tokens":null}}`)
	}))
	defer server.Close()
	got := (&CacheCase{client: New(server.URL, "test-key", nil, false)}).RunSession(context.Background(), "m", 1, nil)
	if len(got) != 1 {
		t.Fatalf("got %d turns, want 1", len(got))
	}
	if got[0].HitObserved {
		t.Errorf("HitObserved = true for null cache field, want false: %+v", got[0])
	}
	if !got[0].InputObserved || got[0].InputTokens != 5000 {
		t.Errorf("turn = %+v, want input observed with 5000", got[0])
	}
}

func TestCacheReasoningEffort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.ReasoningEffort != "none" {
			t.Errorf("reasoning_effort = %q, want none", req.ReasoningEffort)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	defer server.Close()
	bc := Format().Cache(registry.Params{Config: &config.Config{BaseURL: server.URL, APIKey: "k"}, ReasoningEffort: "none"})
	if turns := bc.RunSession(context.Background(), "m", 1, nil); len(turns) != 1 || turns[0].Err != nil {
		t.Fatalf("session failed: %+v", turns)
	}
}
