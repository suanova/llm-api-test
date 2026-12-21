package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/runner"
)

func gateMockHandler(usage string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, `{"choices":[{"delta":{"content":"ok"}}]}`)
		sse(w, usage)
		sse(w, `{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
		sse(w, `[DONE]`)
	}
}

// fastGatePlans shrinks the gate plans so command tests finish in
// milliseconds while exercising the same wiring.
func fastGatePlans(t *testing.T) {
	t.Helper()
	orig := gatePlanTier
	gatePlanTier = func(tier cases.GateTier, l runner.GateLimits) runner.GateTierPlan {
		p := orig(tier, l)
		if !p.Applicable {
			return p
		}
		p.Warmup = 30 * time.Millisecond
		p.MinSteady = 10 * time.Millisecond
		p.SteadyCap = 400 * time.Millisecond
		p.MinValid = 2
		p.RPM = 3000 // 50 req/s
		p.MaxInFlight = 20
		return p
	}
	t.Cleanup(func() { gatePlanTier = orig })
}

func TestGateRunPassAndJSON(t *testing.T) {
	fastGatePlans(t)
	server := httptest.NewServer(gateMockHandler(`{"usage":{"prompt_tokens":5400,"completion_tokens":1000,"prompt_tokens_details":{"cached_tokens":5000}}}`))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "gate.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--scenario", "gate", "--tier", "lt6k")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{"chat:gate", "tier=lt6k", "Conclusion: PASS", "Standard min:", "Cache:"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.GateJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 1 {
		t.Fatalf("got %d reports, want 1", len(reports))
	}
	r := reports[0]
	if r.APIFormat != "chat" || r.Scenario != "gate" || r.Tier != "lt6k" || r.Status != "PASS" {
		t.Errorf("report identity = %+v", r)
	}
	if r.Valid < 2 || r.Valid != r.Steady.Completed {
		t.Errorf("valid/steady completed = %d/%d, want >=2 and equal", r.Valid, r.Steady.Completed)
	}
	if r.Warmup.Completed == 0 {
		t.Error("warmup completed = 0, want > 0")
	}
}

func TestGateRunNoCacheFails(t *testing.T) {
	fastGatePlans(t)
	server := httptest.NewServer(gateMockHandler(`{"usage":{"prompt_tokens":5400,"completion_tokens":1000,"prompt_tokens_details":{"cached_tokens":0}}}`))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "latency", "--scenario", "gate", "--tier", "lt6k")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Conclusion: FAIL") || !strings.Contains(out, "no cache hits observed") {
		t.Errorf("output missing fail/no-cache\noutput:\n%s", out)
	}
}

func TestGateFlagValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--no-stream", "latency", "--scenario", "gate"}, "--no-stream does not apply"},
		{[]string{"latency", "--scenario", "gate", "--input-tokens", "10"}, "cannot be combined with --input-tokens"},
		{[]string{"latency", "--scenario", "gate", "--rps", "1", "--duration", "1s"}, "cannot be combined with --rps/--duration"},
		{[]string{"latency", "--scenario", "gate", "--tier", "nope"}, "unknown --tier"},
		{[]string{"latency", "--scenario", "gate", "--tier", "lt6k", "--messages-total-input", "nope"}, "unknown --messages-total-input"},
		{[]string{"latency", "--scenario", "gate", "--tier", "lt6k", "--declared-tpm", "-1"}, "--declared-* flags must be >= 0"},
		{[]string{"latency", "--scenario", "gate", "--tier", "lt6k", "--fresh-connection"}, "--fresh-connection does not apply"},
		{[]string{"latency", "--scenario", "gate", "--tier", "lt6k", "--iterations", "1"}, "--iterations/--concurrency do not apply"},
		{[]string{"latency", "--scenario", "gate", "--tier", "lt6k", "--reasoning-effort", "high"}, "--reasoning-effort must be none"},
	} {
		args := append([]string{"--config", cfg}, tc.args...)
		code, out := runRoot(t, args...)
		if code != 2 {
			t.Errorf("%v: exit code = %d, want 2\noutput:\n%s", tc.args, code, out)
		}
		if !strings.Contains(out, tc.want) {
			t.Errorf("%v: output missing %q\noutput:\n%s", tc.args, tc.want, out)
		}
	}
}

func TestGateAllTiersNA(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	code, out := runRoot(t, "--config", cfg, "latency", "--scenario", "gate", "--tier", "lt6k", "--declared-context", "500")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "N/A") {
		t.Errorf("output missing N/A\noutput:\n%s", out)
	}
}

func TestParseGateTiers(t *testing.T) {
	tiers, err := parseGateTiers("6-16k, lt6k")
	if err != nil {
		t.Fatalf("parseGateTiers: %v", err)
	}
	if len(tiers) != 2 || tiers[0].Name != "lt6k" || tiers[1].Name != "6-16k" {
		t.Errorf("tiers = %+v, want lt6k then 6-16k", tiers)
	}
	all, err := parseGateTiers("all")
	if err != nil || len(all) != len(cases.GateTiers()) {
		t.Errorf("parseGateTiers(all) = %d tiers, %v", len(all), err)
	}
	if _, err := parseGateTiers("bogus"); err == nil {
		t.Error("parseGateTiers(bogus) did not fail")
	}
}
