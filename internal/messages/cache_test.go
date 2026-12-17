package messages

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/config"
	"llm-api-test/internal/registry"
)

// cacheUsage is the non-streamed JSON body the fake server replies with.
// input is the uncached remainder, matching the Anthropic Messages API: the
// total prompt is input_tokens + cache_read_input_tokens +
// cache_creation_input_tokens.
func cacheUsage(cached, written, input int) string {
	return `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":` + jsonInt(input) + `,"output_tokens":20,"cache_creation_input_tokens":` + jsonInt(written) + `,"cache_read_input_tokens":` + jsonInt(cached) + `}}`
}

func jsonInt(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// messageCacheControl reports whether a message carries a content-block
// cache_control in its decoded JSON content.
func messageCacheControl(m Message) bool {
	blocks, ok := m.Content.([]any)
	if !ok {
		return false
	}
	for _, b := range blocks {
		if bm, ok := b.(map[string]any); ok && bm["cache_control"] != nil {
			return true
		}
	}
	return false
}

func TestCacheSession(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		turn := len(requests)

		if req.Stream {
			t.Errorf("turn %d: request.Stream = true, want false (cache sessions are non-streamed)", turn)
		}
		// System block carries the breakpoint.
		if len(req.System) != 1 || req.System[0].CacheControl == nil || req.System[0].CacheControl.Type != "ephemeral" {
			t.Errorf("turn %d: system block missing cache_control", turn)
		}
		// Tools present; exactly one breakpoint, on the last tool.
		if len(req.Tools) == 0 {
			t.Errorf("turn %d: no tools", turn)
		}
		toolBPs := 0
		for i := range req.Tools {
			if req.Tools[i].CacheControl != nil {
				toolBPs++
				if i != len(req.Tools)-1 {
					t.Errorf("turn %d: breakpoint on tool %d, want only the last", turn, i)
				}
			}
		}
		if toolBPs != 1 {
			t.Errorf("turn %d: %d tool breakpoints, want 1", turn, toolBPs)
		}
		// Exactly one history breakpoint, inside the last message's content
		// block (the Anthropic wire shape).
		histBPs := 0
		for i := range req.Messages {
			if messageCacheControl(req.Messages[i]) {
				histBPs++
				if i != len(req.Messages)-1 {
					t.Errorf("turn %d: breakpoint on message %d, want only the last", turn, i)
				}
			}
		}
		if histBPs != 1 {
			t.Errorf("turn %d: %d history breakpoints, want 1", turn, histBPs)
		}
		// History grows: turn n has 2n-1 messages.
		if want := 2*turn - 1; len(req.Messages) != want {
			t.Errorf("turn %d: %d messages, want %d", turn, len(req.Messages), want)
		}
		// MaxTokens capped so turns are cheap.
		if req.MaxTokens != 300 {
			t.Errorf("turn %d: max_tokens = %d, want 300", turn, req.MaxTokens)
		}

		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			io.WriteString(w, cacheUsage(0, 5000, 0))
		} else {
			io.WriteString(w, cacheUsage(4970, 0, 60))
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 3, nil)
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	if turns[0].Cached != 0 || turns[0].CacheWrite != 5000 || turns[0].InputTokens != 0 {
		t.Errorf("turn 1 = %+v, want cached=0 written=5000 input=0", turns[0])
	}
	if turns[1].Cached != 4970 || turns[1].CacheWrite != 0 || turns[1].InputTokens != 60 {
		t.Errorf("turn 2 = %+v, want cached=4970 written=0 input=60", turns[1])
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

// TestCacheSessionReportsRawUsage pins the raw Anthropic usage fields:
// input_tokens is the uncached remainder and cache reads/writes are reported
// separately; derived totals happen in the runner under the contract.
func TestCacheSessionReportsRawUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, cacheUsage(1000, 50, 100))
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 1, nil)
	if len(turns) != 1 {
		t.Fatalf("got %d turns, want 1", len(turns))
	}
	if turns[0].InputTokens != 100 || turns[0].Cached != 1000 || turns[0].CacheWrite != 50 {
		t.Errorf("turn = %+v, want input=100 cached=1000 written=50", turns[0])
	}
}

func TestCacheSessionAbortsOnError(t *testing.T) {
	n := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 3 {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"boom"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, cacheUsage(0, 5000, 5000))
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 5, nil)
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3 (aborted at turn 3)", len(turns))
	}
	if turns[2].Err == nil {
		t.Error("turn 3: want error, got nil")
	}
	if turns[0].Err != nil || turns[1].Err != nil {
		t.Error("turns before the failure must not carry errors")
	}
}

func TestCacheSessionPresenceFlags(t *testing.T) {
	turns := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turns++
		w.Header().Set("Content-Type", "application/json")
		switch turns {
		case 1:
			io.WriteString(w, `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":5000,"output_tokens":20,"cache_read_input_tokens":0,"cache_creation_input_tokens":5000}}`)
		default:
			io.WriteString(w, `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":60,"output_tokens":20}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	got := (&CacheCase{client: client}).RunSession(context.Background(), "m", 2, nil)
	if !got[0].HitObserved || !got[0].InputObserved || got[0].InputTokens != 5000 {
		t.Errorf("turn 1 = %+v, want observed hit/input with raw input 5000", got[0])
	}
	if got[1].HitObserved {
		t.Errorf("turn 2 = %+v, want HitObserved=false when cache_read field absent", got[1])
	}
	if !got[1].InputObserved || got[1].InputTokens != 60 {
		t.Errorf("turn 2 = %+v, want InputObserved=true raw input 60", got[1])
	}
}

func TestCacheSessionNullHitFieldMissing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":5000,"output_tokens":20,"cache_read_input_tokens":null}}`)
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
	for _, tc := range []struct {
		effort   string
		wantType string
	}{
		{"none", "disabled"},
		{"high", ""},
	} {
		t.Run(tc.effort, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req := decodeRequest(t, r)
				if tc.wantType == "" {
					if req.Thinking != nil {
						t.Errorf("thinking = %+v, want nil", req.Thinking)
					}
				} else if req.Thinking == nil || req.Thinking.Type != tc.wantType {
					t.Errorf("thinking = %+v, want type %q", req.Thinking, tc.wantType)
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":10,"output_tokens":2}}`)
			}))
			defer server.Close()
			bc := Format().Cache(registry.Params{Config: &config.Config{BaseURL: server.URL, APIKey: "k"}, ReasoningEffort: tc.effort})
			if turns := bc.RunSession(context.Background(), "m", 1, nil); len(turns) != 1 || turns[0].Err != nil {
				t.Fatalf("session failed: %+v", turns)
			}
		})
	}
}
