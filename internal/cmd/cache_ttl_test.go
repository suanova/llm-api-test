package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"llm-api-test/internal/runner"
)

// ttlMockServer answers the chat TTL probe sequence: prewarm (0 cached),
// warm (1000 cached), after-wait (afterCached). All responses are streamed.
func ttlMockServer(t *testing.T, afterCached int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.ReadAll(r.Body)
		n := requests.Add(1)
		cached := 0
		switch {
		case n == 2:
			cached = 1000
		case n >= 3:
			cached = afterCached
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, `{"choices":[{"delta":{"content":"CACHE_OK"}}]}`)
		sse(w, fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":2000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":%d}}}`, cached))
		sse(w, "[DONE]")
	}))
	return srv, &requests
}

func TestCacheTTLCommandExpired(t *testing.T) {
	server, requests := ttlMockServer(t, 0)
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "ttl.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "ttl", "--ttl-wait", "1ms", "--cache-wait", "1ms")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "design=ttl") || !strings.Contains(out, "Verdict: cache expired") {
		t.Errorf("output missing ttl/verdict:\n%s", out)
	}
	if got := requests.Load(); got != 3 {
		t.Errorf("requests = %d, want 3", got)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheTTLJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse ttl report: %v\n%s", err, data)
	}
	if len(reports) != 1 || reports[0].Design != "ttl" || reports[0].Verdict != "cache expired" {
		t.Fatalf("reports = %+v, want one cache expired ttl report", reports)
	}
	if reports[0].TTLWaitMS != 1 || len(reports[0].Probes) != 3 {
		t.Errorf("ttl report = %+v, want ttl_wait_ms=1 and 3 probes", reports[0])
	}
}

func TestCacheTTLCommandRetainedExitsOne(t *testing.T) {
	server, _ := ttlMockServer(t, 1000)
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "cache", "--design", "ttl", "--ttl-wait", "1ms", "--cache-wait", "1ms")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Verdict: cache retained") {
		t.Errorf("output missing cache retained:\n%s", out)
	}
}

func TestCacheTTLValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"cache", "--design", "ttl"}, "--ttl-wait"},
		{[]string{"cache", "--design", "ttl", "--ttl-wait", "-1s"}, "--ttl-wait"},
		{[]string{"cache", "--design", "ttl", "--ttl-wait", "1ms", "--turns", "3"}, "--turns"},
		{[]string{"cache", "--design", "ttl", "--ttl-wait", "1ms", "--groups", "2"}, "--groups"},
		{[]string{"--no-stream", "cache", "--design", "ttl", "--ttl-wait", "1ms"}, "--no-stream"},
		{[]string{"cache", "--design", "session", "--ttl-wait", "1ms"}, "--ttl-wait"},
		{[]string{"cache", "--design", "groups", "--ttl-wait", "1ms"}, "--ttl-wait"},
	}
	for _, tc := range tests {
		code, out := runRoot(t, append([]string{"--config", cfg}, tc.args...)...)
		if code != 2 || !strings.Contains(out, tc.want) {
			t.Errorf("%v: code=%d output=%q, want 2 with %q", tc.args, code, out, tc.want)
		}
	}
}
