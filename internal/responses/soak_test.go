package responses

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

func newResponsesSoakCase(t *testing.T, h http.HandlerFunc) *SoakCase {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return &SoakCase{client: New(server.URL, "test-key", nil, true)}
}

// streamResponsesSoak writes one SSE responses stream: a text delta, then
// response.completed.
func streamResponsesSoak(w http.ResponseWriter) {
	writeSSE(w,
		`{"type":"response.output_text.delta","delta":"ok"}`,
		`{"type":"response.completed","response":{"status":"completed"}}`)
}

func TestSoakTurnOK(t *testing.T) {
	sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if !req.Stream {
			t.Error("request.Stream = false, want true")
		}
		if req.MaxOutputTokens == nil || *req.MaxOutputTokens != 64 {
			t.Errorf("max output tokens = %v, want 64 (short turn)", req.MaxOutputTokens)
		}
		if req.Input != cases.SoakShortPrompt {
			t.Errorf("input = %v, want the short soak prompt", req.Input)
		}
		streamResponsesSoak(w)
	})
	tr := sc.RunTurn(context.Background(), "m", false, 5*time.Second)
	if tr.Class != registry.SoakOK {
		t.Fatalf("class = %q (%v), want ok", tr.Class, tr.Err)
	}
	if tr.Total <= 0 || tr.Long {
		t.Errorf("turn = %+v, want total > 0 and short", tr)
	}
}

func TestSoakTurnLongBudget(t *testing.T) {
	sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxOutputTokens == nil || *req.MaxOutputTokens != 512 {
			t.Errorf("max output tokens = %v, want 512 (long turn)", req.MaxOutputTokens)
		}
		if req.Input != cases.SoakLongPrompt {
			t.Errorf("input = %v, want the long soak prompt", req.Input)
		}
		streamResponsesSoak(w)
	})
	tr := sc.RunTurn(context.Background(), "m", true, 5*time.Second)
	if tr.Class != registry.SoakOK || !tr.Long {
		t.Errorf("turn = %+v, want ok and long", tr)
	}
}

func TestSoakTurnIncompleteIsTerminal(t *testing.T) {
	// A long turn that hits max_output_tokens ends with response.incomplete;
	// like chat's finish_reason "length" it is a normal terminal state, not a
	// mid-stream cut.
	sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"partial"}`,
			`{"type":"response.incomplete","response":{"status":"incomplete"}}`)
	})
	tr := sc.RunTurn(context.Background(), "m", true, 5*time.Second)
	if tr.Class != registry.SoakOK {
		t.Fatalf("class = %q (%v), want ok", tr.Class, tr.Err)
	}
}

func TestSoakTurnDropped(t *testing.T) {
	// The server cuts the stream after a delta, before response.completed.
	sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"type":"response.output_text.delta","delta":"partial"}`+"\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		hj := w.(http.Hijacker)
		conn, _, err := hj.Hijack()
		if err != nil {
			return
		}
		conn.Close()
	})
	tr := sc.RunTurn(context.Background(), "m", false, 5*time.Second)
	if tr.Class != registry.SoakDropped {
		t.Fatalf("class = %q (%v), want dropped", tr.Class, tr.Err)
	}
}

func TestSoakTurnFailedEvent(t *testing.T) {
	sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"boom"}}}`)
	})
	tr := sc.RunTurn(context.Background(), "m", false, 5*time.Second)
	if tr.Class != registry.SoakOther {
		t.Fatalf("class = %q (%v), want other", tr.Class, tr.Err)
	}
	if tr.Err == nil || !strings.Contains(tr.Err.Error(), "boom") {
		t.Errorf("err = %v, want the failed response message", tr.Err)
	}
}

func TestSoakTurnStreamErrorEvent(t *testing.T) {
	sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"type":"error","code":"rate_limit_exceeded","message":"overloaded"}`)
	})
	tr := sc.RunTurn(context.Background(), "m", false, 5*time.Second)
	if tr.Class != registry.SoakOther {
		t.Fatalf("class = %q (%v), want other", tr.Class, tr.Err)
	}
	if tr.Err == nil || tr.Err.Error() != "overloaded" {
		t.Errorf("err = %v, want the stream error message", tr.Err)
	}
}

func TestSoakTurnHTTPErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		class  registry.SoakClass
	}{
		{500, registry.SoakHTTP5xx},
		{429, registry.SoakHTTP429},
		{400, registry.SoakHTTP4xx},
	} {
		sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			io.WriteString(w, `{"error":"nope"}`)
		})
		tr := sc.RunTurn(context.Background(), "m", false, 5*time.Second)
		if tr.Class != tc.class {
			t.Errorf("status %d: class = %q (%v), want %q", tc.status, tr.Class, tr.Err, tc.class)
		}
	}
}

func TestSoakTurnStall(t *testing.T) {
	sc := newResponsesSoakCase(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select { // hold the connection open without data until the client gives up
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	tr := sc.RunTurn(context.Background(), "m", false, 80*time.Millisecond)
	if tr.Class != registry.SoakStall {
		t.Fatalf("class = %q (%v), want stall", tr.Class, tr.Err)
	}
	if tr.Total < 80*time.Millisecond {
		t.Errorf("total = %v, want >= the stall window", tr.Total)
	}
}
