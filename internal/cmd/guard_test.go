package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func writeRawConfig(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestContractReviewGateBlocksLiveCommands(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		apiMockHandler(t)(w, r)
	}))
	defer server.Close()
	dir := t.TempDir()
	cfg := writeRawConfig(t, dir, fmt.Sprintf("base_url: %s\napi_key: test-key\nmodels: [m1]\n", server.URL))
	outPath := filepath.Join(t.TempDir(), "out.json")

	commands := [][]string{
		{"compatibility", "chat:basic"},
		{"sanity", "--api-format", "chat"},
		{"semantics", "--api-format", "chat"},
		{"latency", "--iterations", "1", "--concurrency", "1"},
		{"throughput", "--iterations", "1", "--concurrency", "1"},
		{"latency", "--scenario", "gate", "--tier", "lt6k"},
		{"cache", "--turns", "2"},
		{"soak", "--duration", "1s", "--interval", "1s", "--idle-gaps", ""},
		{"profile"},
	}
	for _, args := range commands {
		full := append([]string{"--config", cfg, "-o", outPath}, args...)
		code, out := runRoot(t, full...)
		if code != 2 {
			t.Errorf("%v: exit code = %d, want 2\n%s", args, code, out)
			continue
		}
		if !strings.Contains(out, "contract_reviewed") {
			t.Errorf("%v: output missing contract_reviewed gate:\n%s", args, out)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("server hits = %d, want 0 with unreviewed contract", hits.Load())
	}
}

func TestGuardLimitsInCommand(t *testing.T) {
	t.Run("request limit", func(t *testing.T) {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			apiMockHandler(t)(w, r)
		}))
		defer server.Close()
		cfg := writeRawConfig(t, t.TempDir(), fmt.Sprintf(`base_url: %s
api_key: test-key
models: [m1]
contract_reviewed: true
limits:
  max_requests: 1
`, server.URL))

		code, out := runRoot(t, "--config", cfg, "sanity", "--api-format", "chat")
		if code != 1 {
			t.Fatalf("exit code = %d, want 1\n%s", code, out)
		}
		if hits.Load() != 1 {
			t.Errorf("server hits = %d, want 1", hits.Load())
		}
		if !strings.Contains(out, "guard: request limit reached") {
			t.Errorf("output missing guard refusal:\n%s", out)
		}
	})

	t.Run("output cap", func(t *testing.T) {
		var hits atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			apiMockHandler(t)(w, r)
		}))
		defer server.Close()
		cfg := writeRawConfig(t, t.TempDir(), fmt.Sprintf(`base_url: %s
api_key: test-key
models: [m1]
contract_reviewed: true
limits:
  max_output_tokens: 16
`, server.URL))

		code, out := runRoot(t, "--config", cfg, "sanity", "--api-format", "chat")
		if code != 1 {
			t.Fatalf("exit code = %d, want 1\n%s", code, out)
		}
		if hits.Load() != 0 {
			t.Errorf("server hits = %d, want 0 when every request exceeds the output cap", hits.Load())
		}
		if !strings.Contains(out, "guard: request output cap") {
			t.Errorf("output missing output cap refusal:\n%s", out)
		}
	})
}

func TestOutFileRefusesOverwrite(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		apiMockHandler(t)(w, r)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	out := filepath.Join(t.TempDir(), "out.json")

	if code, output := runRoot(t, "--config", cfg, "-o", out, "compatibility", "chat:basic"); code != 0 {
		t.Fatalf("first run exit code = %d, want 0\n%s", code, output)
	}
	first, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	firstHits := hits.Load()

	code, output := runRoot(t, "--config", cfg, "-o", out, "compatibility", "chat:basic")
	if code != 2 {
		t.Fatalf("overwrite exit code = %d, want 2\n%s", code, output)
	}
	if !strings.Contains(output, "already exists") || !strings.Contains(output, "force") {
		t.Errorf("overwrite refusal = %q, want exists + force hint", output)
	}
	if hits.Load() != firstHits {
		t.Errorf("server hits = %d after refused overwrite, want %d", hits.Load(), firstHits)
	}
	after, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(first) {
		t.Error("refused overwrite modified the output file")
	}

	if code, output := runRoot(t, "--config", cfg, "-o", out, "--force", "compatibility", "chat:basic"); code != 0 {
		t.Fatalf("--force exit code = %d, want 0\n%s", code, output)
	}
	if hits.Load() == firstHits {
		t.Error("--force did not run the command")
	}
}

func TestOutFileRefusesOverwriteAllCommands(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		apiMockHandler(t)(w, r)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	out := filepath.Join(t.TempDir(), "existing.json")
	if err := os.WriteFile(out, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	commands := [][]string{
		{"compatibility", "chat:basic"},
		{"sanity", "--api-format", "chat"},
		{"semantics", "--api-format", "chat"},
		{"latency", "--iterations", "1", "--concurrency", "1"},
		{"throughput", "--iterations", "1", "--concurrency", "1"},
		{"latency", "--scenario", "gate", "--tier", "lt6k"},
		{"cache", "--turns", "2"},
		{"soak", "--duration", "1s", "--interval", "1s", "--idle-gaps", ""},
		{"profile"},
	}
	for _, args := range commands {
		full := append([]string{"--config", cfg, "-o", out}, args...)
		code, output := runRoot(t, full...)
		if code != 2 || !strings.Contains(output, "already exists") || !strings.Contains(output, "force") {
			t.Errorf("%v: code=%d output=%q, want overwrite refusal with force hint", args, code, output)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("server hits = %d, want 0 when all commands refuse overwrite", hits.Load())
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "existing\n" {
		t.Errorf("existing file = %q, want unchanged", got)
	}
}
