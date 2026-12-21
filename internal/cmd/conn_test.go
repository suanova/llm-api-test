package cmd

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llm-api-test/internal/runner"
)

func TestLatencyConnObservability(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "conn.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--iterations", "2", "--concurrency", "1")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Conn:   reused 1/2, new 1, retried 0") {
		t.Errorf("output missing connection line:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(reports))
	}
	r := reports[0]
	if r.ConnTurns != 2 || r.ConnReused != 1 || r.ConnNew != 1 || r.ConnRetried != 0 {
		t.Errorf("conn aggregate = turns %d reused %d new %d retried %d, want 2/1/1/0",
			r.ConnTurns, r.ConnReused, r.ConnNew, r.ConnRetried)
	}
	if len(r.Requests) != 2 || r.Requests[0].Conn == nil || r.Requests[1].Conn == nil {
		t.Fatalf("requests missing conn observations: %+v", r.Requests)
	}
	if r.Requests[0].Conn.New != 1 || r.Requests[0].Conn.Reused != 0 {
		t.Errorf("request 0 conn = %+v, want new connection", r.Requests[0].Conn)
	}
	if r.Requests[1].Conn.Reused != 1 || r.Requests[1].Conn.New != 0 || !r.Requests[1].Conn.WasIdle {
		t.Errorf("request 1 conn = %+v, want reused idle connection", r.Requests[1].Conn)
	}
}

func TestFreshConnectionDisablesReuseObservation(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "latency", "--iterations", "2", "--concurrency", "1", "--fresh-connection")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Conn:   reused 0/2, new 2, retried 0") {
		t.Errorf("fresh-connection output missing new-connection line:\n%s", out)
	}
}

func TestSoakConnObservability(t *testing.T) {
	server := httptest.NewServer(soakMockHandler(0))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "soak.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "soak",
		"--duration", "300ms", "--interval", "100ms", "--stall", "80ms", "--idle-gaps", "")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "conn: reused 2/3 turns, new 1, retried 0") {
		t.Errorf("soak output missing connection line:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.SoakJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(reports))
	}
	r := reports[0]
	if r.ConnTurns != 3 || r.ConnReused != 2 || r.ConnNew != 1 || r.ConnRetried != 0 {
		t.Errorf("soak conn aggregate = turns %d reused %d new %d retried %d, want 3/2/1/0",
			r.ConnTurns, r.ConnReused, r.ConnNew, r.ConnRetried)
	}
}
