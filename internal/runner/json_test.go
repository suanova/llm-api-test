package runner

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/registry"
)

// StatsJSON must carry p90 alongside p50/p95/p99 (the vendor benchmark's
// percentile set).
func TestStatsJSONIncludesP90(t *testing.T) {
	s := Summary{P50: time.Second, P90: 2 * time.Second, P95: 3 * time.Second, P99: 4 * time.Second, Min: time.Second, Max: 4 * time.Second}
	if got := statsJSON(s).P90; got != 2000 {
		t.Errorf("statsJSON P90 = %d ms, want 2000", got)
	}
}

func TestFloatStatsJSONIncludesP90(t *testing.T) {
	f := FloatSummary{P50: 1, P90: 2, P95: 3, P99: 4, Min: 1, Max: 4}
	if got := floatStatsJSON(f).P90; got != 2 {
		t.Errorf("floatStatsJSON P90 = %v, want 2", got)
	}
}

// The JSON report carries one entry per request so the vendor benchmark's
// per-request statistics can be recomputed: tpot_ms is the decode time per
// output token (total-ttft)/completion, otps is its reciprocal, and failed
// requests keep their error instead of timings.
func TestBenchmarkJSONRequests(t *testing.T) {
	rep := BenchmarkReport{
		Mode: "throughput", Stream: true, TotalRequests: 2,
		Total:             Summary{P90: 90 * time.Millisecond},
		InputTokens:       5030,
		CachedTokens:      4970,
		CacheHitRate:      4970.0 / 5030,
		InputTokensPerSec: 1234.5,
		Samples: []registry.Metrics{
			{TTFB: 10 * time.Millisecond, TTFT: 20 * time.Millisecond, Total: 120 * time.Millisecond,
				CompletionTokens: 10, PromptTokens: 5030, CachedTokens: 4970, ReasoningTokens: 4, Chunks: 10},
			{Err: errBoom},
		},
	}
	j := rep.JSON("m", "http://x", "chat")

	if len(j.Requests) != 2 {
		t.Fatalf("Requests = %d, want 2", len(j.Requests))
	}
	r0 := j.Requests[0]
	// (120-20)ms / 10 output tokens = 10ms per token → 100 tok/s.
	if r0.TPOTMS != 10 {
		t.Errorf("TPOTMS = %v, want 10", r0.TPOTMS)
	}
	if math.Abs(r0.OTPS-100) > 0.001 {
		t.Errorf("OTPS = %v, want 100", r0.OTPS)
	}
	if r0.TTFBMS != 10 || r0.TTFTMS != 20 || r0.TotalMS != 120 {
		t.Errorf("request timings wrong: %+v", r0)
	}
	if r0.PromptTokens != 5030 || r0.CachedTokens != 4970 || r0.Chunks != 10 {
		t.Errorf("request tokens/chunks wrong: %+v", r0)
	}
	if r0.ReasoningTokens != 4 {
		t.Errorf("ReasoningTokens = %d, want 4", r0.ReasoningTokens)
	}
	if j.Requests[1].Error == "" {
		t.Error("failed request lost its error")
	}
	if j.Total.P90 != 90 {
		t.Errorf("Total.P90 = %d ms, want 90", j.Total.P90)
	}
	if j.InputTokens != 5030 || j.InputTokensPerSec != 1234.5 {
		t.Errorf("input rate fields wrong: %+v", j)
	}
	if j.CachedTokens != 4970 || math.Abs(j.CacheHitRate-4970.0/5030) > 1e-9 {
		t.Errorf("cache fields wrong: %+v", j)
	}
}

// fakeIntentCase wraps fakeCase with a non-default intent.
type fakeIntentCase struct {
	*fakeCase
	intent registry.CompatIntent
}

func (f fakeIntentCase) Intent() registry.CompatIntent { return f.intent }

func TestBuildCompatJSONVerdictIntentEvidence(t *testing.T) {
	run := 0
	results := []CaseResult{{
		Case: fakeIntentCase{
			fakeCase: &fakeCase{id: "f:auth", name: "auth", res: &registry.CompatResult{Verdict: registry.VerdictPass}, run: &run},
			intent:   registry.IntentNegative,
		},
		Result: &registry.CompatResult{
			Verdict:   registry.VerdictPass,
			Exchanges: []registry.Exchange{{HTTPStatus: 401, Error: json.RawMessage(`{"message":"bad key"}`)}},
		},
	}}
	j := BuildCompatJSON("m", "http://x", "chat", true, results)
	if len(j.Cases) != 1 {
		t.Fatalf("Cases = %d, want 1", len(j.Cases))
	}
	c := j.Cases[0]
	if c.Intent != "negative" {
		t.Errorf("Intent = %q, want negative", c.Intent)
	}
	if c.Verdict != "PASS" {
		t.Errorf("Verdict = %q, want PASS", c.Verdict)
	}
	if !c.Support {
		t.Error("Support = false, want true")
	}
	if len(c.Evidence) != 1 {
		t.Fatalf("Evidence = %d, want 1", len(c.Evidence))
	}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"http_status":401`, `"intent":"negative"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("json missing %s: %s", want, b)
		}
	}
}

func TestBenchmarkJSONFailureStats(t *testing.T) {
	started := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	finished := started.Add(30 * time.Second)
	rep := BenchmarkReport{
		Mode: "latency", Stream: true, TotalRequests: 2, Failed: 1,
		Started: started, Finished: finished,
		ValidTTFB: 2, ValidTTFT: 1, ValidTotal: 2,
		SlowTTFT5s: 1, SlowTTFT10s: 1, SlowTTFT20s: 1,
		AssertionChecked: 2, AssertionPassed: 1,
		Samples: []registry.Metrics{
			{Started: started.Add(time.Second), TTFT: 21 * time.Second, Asserted: true, AssertOK: true},
			{Started: started.Add(2 * time.Second), Err: errBoom, TTFB: 5 * time.Millisecond,
				Total: 11 * time.Millisecond, Asserted: true},
		},
	}
	j := rep.JSON("m", "http://x", "chat")
	if j.StartedAt != "2026-12-17T15:00:00Z" || j.FinishedAt != "2026-12-17T15:00:30Z" {
		t.Errorf("started/finished = %q/%q", j.StartedAt, j.FinishedAt)
	}
	if j.Valid == nil || j.Valid.TTFB != 2 || j.Valid.TTFT != 1 || j.Valid.Total != 2 {
		t.Errorf("Valid = %+v, want ttfb=2 ttft=1 total=2", j.Valid)
	}
	if j.Slow == nil || j.Slow.GT5s != 1 || j.Slow.GT10s != 1 || j.Slow.GT20s != 1 {
		t.Errorf("Slow = %+v, want gt_5s/10s/20s = 1/1/1", j.Slow)
	}
	if j.Assertion == nil || j.Assertion.Checked != 2 || j.Assertion.Passed != 1 {
		t.Errorf("Assertion = %+v, want checked=2 passed=1", j.Assertion)
	}
	if len(j.Requests) != 2 {
		t.Fatalf("Requests = %d, want 2", len(j.Requests))
	}
	r0, r1 := j.Requests[0], j.Requests[1]
	if r0.StartedAt != "2026-12-17T15:00:01Z" || r0.AnswerOK == nil || !*r0.AnswerOK {
		t.Errorf("request[0] started_at/answer_ok = %q/%v", r0.StartedAt, r0.AnswerOK)
	}
	if r1.StartedAt != "2026-12-17T15:00:02Z" || r1.AnswerOK == nil || *r1.AnswerOK {
		t.Errorf("request[1] started_at/answer_ok = %q/%v", r1.StartedAt, r1.AnswerOK)
	}
	if r1.TTFBMS != 5 || r1.TotalMS != 11 || r1.Error == "" {
		t.Errorf("failed request lost partial timings/error: %+v", r1)
	}
}
