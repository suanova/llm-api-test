package httpx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"testing"
	"time"
)

func TestConnTraceReuse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	client := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}

	do := func() ConnSnapshot {
		trace := NewConnTrace()
		ctx := WithConnTrace(context.Background(), trace)
		req, err := http.NewRequestWithContext(WithClientTrace(ctx), "GET", srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return trace.Snapshot()
	}

	first := do()
	if first.Attempts != 1 || first.Reused != 0 || first.New != 1 || first.WasIdle || first.Retried {
		t.Errorf("first snapshot = %+v, want one new connection", first)
	}
	time.Sleep(2 * time.Millisecond)
	second := do()
	if second.Attempts != 1 || second.Reused != 1 || second.New != 0 || !second.WasIdle || second.Retried {
		t.Errorf("second snapshot = %+v, want one reused idle connection", second)
	}
	if second.IdleMS <= 0 {
		t.Errorf("second idle_ms = %d, want > 0", second.IdleMS)
	}
}

func TestConnTraceRetry(t *testing.T) {
	trace := NewConnTrace()
	trace.record(httptraceGotConn(true, true, 5*time.Second))
	trace.record(httptraceGotConn(false, false, 0))
	snap := trace.Snapshot()
	if snap.Attempts != 2 || snap.Reused != 1 || snap.New != 1 || !snap.WasIdle || snap.IdleMS != 5000 || !snap.Retried {
		t.Errorf("snapshot = %+v, want 2 attempts, reused+new, idle 5000, retried", snap)
	}
}

func TestWithClientTraceNoCollector(t *testing.T) {
	ctx := context.Background()
	if got := WithClientTrace(ctx); got != ctx {
		t.Error("WithClientTrace changed ctx without a collector")
	}
	var nilTrace *ConnTrace
	if snap := nilTrace.Snapshot(); snap != (ConnSnapshot{}) {
		t.Errorf("nil trace snapshot = %+v, want zero", snap)
	}
}

func httptraceGotConn(reused, wasIdle bool, idle time.Duration) httptrace.GotConnInfo {
	return httptrace.GotConnInfo{Reused: reused, WasIdle: wasIdle, IdleTime: idle}
}
