package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/registry"
)

func TestDurationSummary(t *testing.T) {
	// 1s..10s: nearest-rank p50 = 6s, p95 = 10s, p99 = 10s.
	durs := []time.Duration{
		1e9, 2e9, 3e9, 4e9, 5e9, 6e9, 7e9, 8e9, 9e9, 10e9,
	}
	s := durationSummary(durs)
	if s.Min != 1e9 || s.Max != 10e9 {
		t.Errorf("min/max = %v/%v, want 1s/10s", s.Min, s.Max)
	}
	if s.P50 != 6e9 {
		t.Errorf("p50 = %v, want 6s", s.P50)
	}
	if s.P95 != 10e9 || s.P99 != 10e9 {
		t.Errorf("p95/p99 = %v/%v, want 10s/10s", s.P95, s.P99)
	}
}

// P90 backs the vendor benchmark's percentile set (P50/P90/P99). With 100
// values 1ms..100ms the nearest-rank index is (90*100)/100 = 90 → 91ms.
func TestDurationSummaryP90(t *testing.T) {
	durs := make([]time.Duration, 100)
	for i := range durs {
		durs[i] = time.Duration(i+1) * time.Millisecond
	}
	if got := durationSummary(durs).P90; got != 91*time.Millisecond {
		t.Errorf("P90 = %v, want 91ms", got)
	}
}

func TestFloatSummaryP90(t *testing.T) {
	vals := make([]float64, 100)
	for i := range vals {
		vals[i] = float64(i + 1)
	}
	if got := floatSummary(vals).P90; got != 91 {
		t.Errorf("P90 = %v, want 91", got)
	}
}

func TestIntSummaryP90(t *testing.T) {
	vals := make([]int, 100)
	for i := range vals {
		vals[i] = i + 1
	}
	if got := intSummary(vals).P90; got != 91 {
		t.Errorf("P90 = %v, want 91", got)
	}
}

// Every text formatter must carry the p90 value into the report lines.
func TestFormattersIncludeP90(t *testing.T) {
	s := Summary{P50: time.Second, P90: 2 * time.Second, P95: 3 * time.Second, P99: 4 * time.Second, Min: time.Second, Max: 4 * time.Second}
	if out := FormatSummary(s); !strings.Contains(out, "p90=2s") {
		t.Errorf("FormatSummary = %q, want p90=2s", out)
	}
	if out := FormatSummaryMs1(s); !strings.Contains(out, "p90=2000.0ms") {
		t.Errorf("FormatSummaryMs1 = %q, want p90=2000.0ms", out)
	}
	f := FloatSummary{P50: 1, P90: 2, P95: 3, P99: 4, Min: 1, Max: 4}
	if out := FormatFloatSummary(f); !strings.Contains(out, "p90=2.0") {
		t.Errorf("FormatFloatSummary = %q, want p90=2.0", out)
	}
	i := IntSummary{P50: 1, P90: 2, P95: 3, P99: 4, Min: 1, Max: 4}
	if out := FormatIntSummary(i); !strings.Contains(out, "p90=2") {
		t.Errorf("FormatIntSummary = %q, want p90=2", out)
	}
}

func TestAggregateExcludesFailed(t *testing.T) {
	ms := []registry.Metrics{
		{Total: 2 * time.Second, TTFB: 100 * time.Millisecond, TTFT: 200 * time.Millisecond,
			CompletionTokens: 10, ContentBytes: 20, Chunks: 4},
		{Err: errBoom},
	}
	r := aggregate(ms)
	if r.TotalRequests != 2 || r.Failed != 1 {
		t.Errorf("TotalRequests/Failed = %d/%d, want 2/1", r.TotalRequests, r.Failed)
	}
	if r.Total.P50 != 2*time.Second {
		t.Errorf("Total.P50 = %v, want 2s", r.Total.P50)
	}
	if r.AvgContentBytes != 20 || r.AvgChunks != 4 {
		t.Errorf("AvgContentBytes/AvgChunks = %d/%d, want 20/4", r.AvgContentBytes, r.AvgChunks)
	}
	if r.Tokens.Completion.P50 != 10 {
		t.Errorf("Completion.P50 = %d, want 10", r.Tokens.Completion.P50)
	}
}

var errBoom = context.Canceled

// The aggregate sums prompt and cache-read tokens over successful requests
// (input throughput and observed cache hit rate derive from them); failed
// requests contribute to neither.
func TestAggregateSumsInputAndCache(t *testing.T) {
	ms := []registry.Metrics{
		{Total: time.Second, PromptTokens: 100, CachedTokens: 80},
		{Total: time.Second, PromptTokens: 100, CachedTokens: 20},
		{Err: errBoom, PromptTokens: 999, CachedTokens: 999},
	}
	r := aggregate(ms)
	if r.InputTokens != 200 || r.CachedTokens != 100 {
		t.Errorf("InputTokens/CachedTokens = %d/%d, want 200/100", r.InputTokens, r.CachedTokens)
	}
	if r.CacheHitRate != 0.5 {
		t.Errorf("CacheHitRate = %v, want 0.5", r.CacheHitRate)
	}
}

// The report keeps one sample per request (failed ones included, with their
// error) for the JSON per-request array.
func TestAggregateKeepsSamples(t *testing.T) {
	ms := []registry.Metrics{
		{Total: time.Second, PromptTokens: 100},
		{Err: errBoom},
	}
	r := aggregate(ms)
	if len(r.Samples) != 2 {
		t.Fatalf("Samples = %d, want 2 (failed requests included)", len(r.Samples))
	}
	if r.Samples[0].PromptTokens != 100 {
		t.Errorf("Samples[0].PromptTokens = %d, want 100", r.Samples[0].PromptTokens)
	}
	if r.Samples[1].Err == nil {
		t.Error("failed sample lost its error")
	}
}

func TestRunCompatGating(t *testing.T) {
	run := 0
	cases := []registry.CompatCase{
		&fakeCase{id: "f:basic", name: "basic", res: &registry.CompatResult{Verdict: registry.VerdictFail, Detail: "boom"}, run: &run},
		&fakeCase{id: "f:seed", name: "seed", res: &registry.CompatResult{Verdict: registry.VerdictPass}, run: &run},
	}
	results := RunCompat(context.Background(), cases, "m", nil)
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if run != 1 {
		t.Errorf("cases executed %d times, want 1 (seed must be skipped)", run)
	}
	if results[1].Result.Verdict != registry.VerdictNotRun || results[1].Result.Detail != "skipped: basic failed" {
		t.Errorf("skipped result = %+v, want NOT_RUN with 'skipped: basic failed'", results[1].Result)
	}
	if !AnyFailed(results) {
		t.Error("AnyFailed = false, want true")
	}
}

func TestRunCompatAllPass(t *testing.T) {
	run := 0
	cases := []registry.CompatCase{
		&fakeCase{id: "f:basic", name: "basic", res: &registry.CompatResult{Verdict: registry.VerdictPass}, run: &run},
		&fakeCase{id: "f:seed", name: "seed", res: &registry.CompatResult{Verdict: registry.VerdictPass}, run: &run},
	}
	results := RunCompat(context.Background(), cases, "m", nil)
	if run != 2 {
		t.Errorf("cases executed %d times, want 2", run)
	}
	if AnyFailed(results) {
		t.Error("AnyFailed = true, want false")
	}
}

func TestRunCompatInconclusiveIsNotPass(t *testing.T) {
	run := 0
	cases := []registry.CompatCase{
		&fakeCase{id: "f:basic", name: "basic", res: &registry.CompatResult{Verdict: registry.VerdictPass}, run: &run},
		&fakeCase{id: "f:seed", name: "seed", res: &registry.CompatResult{Verdict: registry.VerdictInconclusive}, run: &run},
	}
	results := RunCompat(context.Background(), cases, "m", nil)
	if run != 2 {
		t.Errorf("cases executed %d times, want 2", run)
	}
	if !AnyFailed(results) {
		t.Error("AnyFailed = false, want true (INCONCLUSIVE is not a pass)")
	}
}

// Gating applies only when the first selected case is a basic case: probe-only
// or subset runs execute every selected case.
func TestRunCompatNoGatingWithoutBasic(t *testing.T) {
	run := 0
	cases := []registry.CompatCase{
		&fakeCase{id: "f:probe-a", name: "probe-a", res: &registry.CompatResult{Verdict: registry.VerdictInconclusive}, run: &run},
		&fakeCase{id: "f:probe-b", name: "probe-b", res: &registry.CompatResult{Verdict: registry.VerdictPass}, run: &run},
	}
	results := RunCompat(context.Background(), cases, "m", nil)
	if run != 2 {
		t.Errorf("cases executed %d times, want 2", run)
	}
	if results[1].Result.Verdict != registry.VerdictPass {
		t.Errorf("second result verdict = %q, want PASS (not gated)", results[1].Result.Verdict)
	}
	if !AnyFailed(results) {
		t.Error("AnyFailed = false, want true (first case INCONCLUSIVE)")
	}
}

func TestRunBenchmark(t *testing.T) {
	bc := fakeBenchmarkCase{}
	r := RunBenchmark(context.Background(), bc, "m", staticPrompt("pong"), 2, 3, nil)
	if r.TotalRequests != 6 {
		t.Errorf("TotalRequests = %d, want 6", r.TotalRequests)
	}
	if r.Failed != 0 {
		t.Errorf("Failed = %d, want 0", r.Failed)
	}
	if r.RPS <= 0 {
		t.Error("RPS = 0, want > 0")
	}
	if r.Total.P50 != 100*time.Millisecond {
		t.Errorf("Total.P50 = %v, want 100ms", r.Total.P50)
	}
	if got := r.TPS.P50; got < 55 || got > 56 { // 5 tokens / (100-10)ms
		t.Errorf("TPS.P50 = %v, want ~55.6", got)
	}
	if r.AvgContentBytes != 5 || r.AvgChunks != 5 {
		t.Errorf("AvgContentBytes/AvgChunks = %d/%d, want 5/5", r.AvgContentBytes, r.AvgChunks)
	}
}

type fakeCase struct {
	id   string
	name string
	res  *registry.CompatResult
	run  *int
}

func (f *fakeCase) ID() string   { return f.id }
func (f *fakeCase) Name() string { return f.name }
func (f *fakeCase) Desc() string { return "fake" }

func (f *fakeCase) Intent() registry.CompatIntent { return registry.IntentPositive }

func (f *fakeCase) Run(ctx context.Context, model string) *registry.CompatResult {
	*f.run++
	return f.res
}

type fakeBenchmarkCase struct{}

func (fakeBenchmarkCase) ID() string   { return "fake:benchmark" }
func (fakeBenchmarkCase) Desc() string { return "fake" }

func (fakeBenchmarkCase) Run(ctx context.Context, model, prompt string) *registry.Metrics {
	return &registry.Metrics{
		Total:            100 * time.Millisecond,
		TTFB:             10 * time.Millisecond,
		TTFT:             20 * time.Millisecond,
		CompletionTokens: 5,
		PromptTokens:     10,
		ContentBytes:     5,
		Chunks:           5,
	}
}

// Failed samples keep the timings they already observed and stay visible in
// the valid counts; token/throughput aggregates remain success-only.
func TestAggregateKeepsFailedTimings(t *testing.T) {
	ms := []registry.Metrics{
		{TTFB: 10 * time.Millisecond, TTFT: 20 * time.Millisecond, Total: 100 * time.Millisecond,
			CompletionTokens: 5, PromptTokens: 10, ContentBytes: 3, Chunks: 2},
		{Err: errBoom, TTFB: 15 * time.Millisecond, TTFT: 30 * time.Millisecond, Total: 200 * time.Millisecond,
			CompletionTokens: 99, PromptTokens: 999, ContentBytes: 50, Chunks: 9, Asserted: true},
	}
	r := aggregate(ms)
	if r.TotalRequests != 2 || r.Failed != 1 {
		t.Errorf("TotalRequests/Failed = %d/%d, want 2/1", r.TotalRequests, r.Failed)
	}
	if r.ValidTTFB != 2 || r.ValidTTFT != 2 || r.ValidTotal != 2 {
		t.Errorf("valid counts = %d/%d/%d, want 2/2/2", r.ValidTTFB, r.ValidTTFT, r.ValidTotal)
	}
	if r.TTFB.P50 != 15*time.Millisecond || r.TTFB.Min != 10*time.Millisecond || r.TTFB.Max != 15*time.Millisecond {
		t.Errorf("TTFB summary = %+v, want min=10ms p50=15ms max=15ms", r.TTFB)
	}
	if r.TTFT.P50 != 30*time.Millisecond || r.TTFT.Min != 20*time.Millisecond || r.TTFT.Max != 30*time.Millisecond {
		t.Errorf("TTFT summary = %+v, want min=20ms p50=30ms max=30ms", r.TTFT)
	}
	if r.Total.P50 != 200*time.Millisecond || r.Total.Min != 100*time.Millisecond || r.Total.Max != 200*time.Millisecond {
		t.Errorf("Total summary = %+v, want min=100ms p50=200ms max=200ms", r.Total)
	}
	if r.AvgContentBytes != 3 || r.AvgChunks != 2 {
		t.Errorf("AvgContentBytes/AvgChunks = %d/%d, want 3/2 (success only)", r.AvgContentBytes, r.AvgChunks)
	}
	if r.Tokens.Completion.P50 != 5 || r.InputTokens != 10 {
		t.Errorf("token aggregates = completion %d input %d, want success-only 5/10", r.Tokens.Completion.P50, r.InputTokens)
	}
	if r.AssertionChecked != 1 || r.AssertionPassed != 0 {
		t.Errorf("assertion = %d/%d, want checked=1 passed=0", r.AssertionChecked, r.AssertionPassed)
	}
}

func TestAggregateSlowTTFT(t *testing.T) {
	ms := []registry.Metrics{
		{Total: time.Second, TTFT: 5 * time.Second},
		{Total: time.Second, TTFT: 5*time.Second + time.Millisecond},
		{Total: time.Second, TTFT: 10 * time.Second},
		{Total: time.Second, TTFT: 10*time.Second + time.Millisecond},
		{Total: time.Second, TTFT: 20 * time.Second, Err: errBoom},
		{Total: time.Second, TTFT: 20*time.Second + time.Millisecond},
	}
	r := aggregate(ms)
	if r.ValidTTFT != 6 {
		t.Errorf("ValidTTFT = %d, want 6 (failed sample included)", r.ValidTTFT)
	}
	if r.SlowTTFT5s != 5 || r.SlowTTFT10s != 3 || r.SlowTTFT20s != 1 {
		t.Errorf("slow counts 5/10/20 = %d/%d/%d, want 5/3/1", r.SlowTTFT5s, r.SlowTTFT10s, r.SlowTTFT20s)
	}
}

func TestAggregateAssertionCounts(t *testing.T) {
	ms := []registry.Metrics{
		{Asserted: true, AssertOK: true},
		{Asserted: true, AssertOK: false, Err: errBoom},
		{},
	}
	r := aggregate(ms)
	if r.AssertionChecked != 2 || r.AssertionPassed != 1 {
		t.Errorf("assertion checked/passed = %d/%d, want 2/1", r.AssertionChecked, r.AssertionPassed)
	}
}
