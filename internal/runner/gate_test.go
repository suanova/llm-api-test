package runner

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

func gateTier(t *testing.T, name string) cases.GateTier {
	t.Helper()
	tier, ok := cases.GateTierByName(name)
	if !ok {
		t.Fatalf("unknown gate tier %q", name)
	}
	return tier
}

func TestPlanGateTiersDefault(t *testing.T) {
	want := []struct {
		name                  string
		sample, rpm, inFlight int
		timeout               time.Duration
		steadyCap             time.Duration
	}{
		{"lt6k", 5400, 125, 172, 80 * time.Second, 5 * time.Minute},
		{"6-16k", 14400, 51, 72, 84 * time.Second, 300 * time.Minute / 51},
		{"16-32k", 28800, 26, 38, 92 * time.Second, 300 * time.Minute / 26},
		{"32-64k", 57600, 13, 21, 108 * time.Second, 300 * time.Minute / 13},
		{"64-128k", 115200, 6, 11, 140 * time.Second, 50 * time.Minute},
		{"128-256k", 230400, 3, 7, 200 * time.Second, 100 * time.Minute},
	}
	for _, w := range want {
		p := PlanGateTier(gateTier(t, w.name), GateLimits{})
		if !p.Applicable {
			t.Fatalf("%s: plan not applicable (%s)", w.name, p.Note)
		}
		if p.SampleInput != w.sample || p.RPM != w.rpm || p.MaxInFlight != w.inFlight {
			t.Errorf("%s: sample/rpm/in-flight = %d/%d/%d, want %d/%d/%d",
				w.name, p.SampleInput, p.RPM, p.MaxInFlight, w.sample, w.rpm, w.inFlight)
		}
		if p.RequestTimeout != w.timeout {
			t.Errorf("%s: timeout = %s, want %s", w.name, p.RequestTimeout, w.timeout)
		}
		if p.Warmup != 60*time.Second {
			t.Errorf("%s: warmup = %s, want 60s", w.name, p.Warmup)
		}
		if p.SteadyCap != w.steadyCap {
			t.Errorf("%s: steady cap = %s, want %s", w.name, p.SteadyCap, w.steadyCap)
		}
		if p.MinValid != 100 || p.MinSteady != 5*time.Minute || p.JudgeP99 {
			t.Errorf("%s: min_valid/steady/p99 = %d/%s/%v, want 100/5m/false", w.name, p.MinValid, p.MinSteady, p.JudgeP99)
		}
	}
}

func TestPlanGateTierDeclaredContext(t *testing.T) {
	p := PlanGateTier(gateTier(t, "64-128k"), GateLimits{ContextTokens: 128000})
	if !p.Applicable || p.SampleInput != 114300 {
		t.Errorf("64-128k with 128K context: applicable/sample = %v/%d, want true/114300", p.Applicable, p.SampleInput)
	}
	p = PlanGateTier(gateTier(t, "128-256k"), GateLimits{ContextTokens: 128000})
	if p.Applicable {
		t.Errorf("128-256k with 128K context: applicable = true (sample %d), want false", p.SampleInput)
	}
	if p.Note == "" {
		t.Error("N/A plan has an empty note")
	}
	p = PlanGateTier(gateTier(t, "6-16k"), GateLimits{ContextTokens: 8000})
	if !p.Applicable || p.SampleInput != 6300 {
		t.Errorf("6-16k with 8K context: applicable/sample = %v/%d, want true/6300", p.Applicable, p.SampleInput)
	}
	p = PlanGateTier(gateTier(t, "16-32k"), GateLimits{ContextTokens: 8000})
	if p.Applicable {
		t.Error("16-32k with 8K context: applicable = true, want false")
	}
}

func TestPlanGateTierDeclaredLimits(t *testing.T) {
	// TPM below 1M: RPM = floor(TPM*0.8/(sample+1000)).
	p := PlanGateTier(gateTier(t, "lt6k"), GateLimits{TPM: 500000})
	if p.RPM != 62 || p.MaxInFlight != 86 {
		t.Errorf("TPM 500k: rpm/in-flight = %d/%d, want 62/86", p.RPM, p.MaxInFlight)
	}
	// Declared RPM below the formula: rpm = floor(rpm*0.8).
	p = PlanGateTier(gateTier(t, "lt6k"), GateLimits{RPM: 50})
	if p.RPM != 40 || p.MaxInFlight != 55 {
		t.Errorf("RPM 50: rpm/in-flight = %d/%d, want 40/55", p.RPM, p.MaxInFlight)
	}
	// Declared concurrency below the in-flight cap caps both.
	p = PlanGateTier(gateTier(t, "lt6k"), GateLimits{Concurrency: 10})
	if p.MaxInFlight != 10 || p.RPM != 10 {
		t.Errorf("concurrency 10: rpm/in-flight = %d/%d, want 10/10", p.RPM, p.MaxInFlight)
	}
	// A tiny declared TPM rounds RPM to zero: the tier is N/A.
	p = PlanGateTier(gateTier(t, "128-256k"), GateLimits{TPM: 1000})
	if p.Applicable || p.Note == "" {
		t.Errorf("tiny TPM: applicable/note = %v/%q, want false with note", p.Applicable, p.Note)
	}
}

func TestPlanGateTierP99(t *testing.T) {
	p := PlanGateTier(gateTier(t, "lt6k"), GateLimits{JudgeP99: true})
	if !p.JudgeP99 || p.MinValid != 300 {
		t.Errorf("p99: judge/min_valid = %v/%d, want true/300", p.JudgeP99, p.MinValid)
	}
	if want := 900 * time.Minute / 125; p.SteadyCap != want {
		t.Errorf("p99 steady cap = %s, want %s", p.SteadyCap, want)
	}
}

func gateMetric(promptTokens, completion, cached int, ttft time.Duration, started time.Time) registry.Metrics {
	return registry.Metrics{
		PromptTokens:     promptTokens,
		CompletionTokens: completion,
		CachedTokens:     cached,
		HitObserved:      true,
		InputObserved:    true,
		Terminal:         true,
		TTFT:             ttft,
		Total:            ttft + time.Second,
		Started:          started,
	}
}

func gateReport(t *testing.T, name string) GateTierReport {
	t.Helper()
	plan := PlanGateTier(gateTier(t, name), GateLimits{})
	plan.MinSteady = 5 * time.Minute
	return GateTierReport{CaseID: "chat:gate", Tier: plan.Tier, Plan: plan, Steady: GatePhaseStats{Elapsed: 5 * time.Minute}}
}

func TestAnalyzeGatePass(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GatePass {
		t.Fatalf("status = %s (%v), want PASS", r.Status, r.Reasons)
	}
	if r.Valid != 100 || r.OutOfTier != 0 {
		t.Errorf("valid/out_of_tier = %d/%d, want 100/0", r.Valid, r.OutOfTier)
	}
	if r.TTFT.P50 != 100*time.Millisecond || r.CompletionTokens.P50 != 1000 {
		t.Errorf("ttft p50/completion p50 = %s/%d, want 100ms/1000", r.TTFT.P50, r.CompletionTokens.P50)
	}
	if r.Cache.Status != "stable" || r.Cache.CoverageMedian == nil || *r.Cache.CoverageMedian < 0.89 {
		t.Errorf("cache = %+v, want stable with ~0.9 coverage", r.Cache)
	}
	if !r.P50OK || !r.P90OK || r.P99OK != nil {
		t.Errorf("threshold checks = %v/%v/%v, want true/true/nil", r.P50OK, r.P90OK, r.P99OK)
	}
}

func TestAnalyzeGateThresholdFail(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 4*time.Second, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateFail {
		t.Fatalf("status = %s (%v), want FAIL", r.Status, r.Reasons)
	}
	if !strings.Contains(strings.Join(r.Reasons, ";"), "p50") {
		t.Errorf("reasons = %v, want a p50 threshold failure", r.Reasons)
	}
}

func TestAnalyzeGateCacheMissing(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
		if i < 10 {
			samples[i].HitObserved = false
			samples[i].CachedTokens = 0
		}
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateInconclusive {
		t.Fatalf("status = %s (%v), want INCONCLUSIVE", r.Status, r.Reasons)
	}
	if r.Cache.HitFieldObserved != 90 || r.Cache.HitFieldMissing != 10 {
		t.Errorf("cache observed/missing = %d/%d, want 90/10", r.Cache.HitFieldObserved, r.Cache.HitFieldMissing)
	}
}

func TestAnalyzeGateNoCacheObserved(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 0, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateFail || r.Cache.Status != "no_cache_observed" {
		t.Fatalf("status/cache = %s/%s (%v), want FAIL/no_cache_observed", r.Status, r.Cache.Status, r.Reasons)
	}
}

func TestAnalyzeGateCacheUnstableHalves(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		cached := 9000
		if i >= 50 {
			cached = 7500
		}
		samples[i] = gateMetric(10000, 1000, cached, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateInconclusive || r.Cache.Status != "inconclusive" {
		t.Fatalf("status/cache = %s/%s (%v), want INCONCLUSIVE/inconclusive", r.Status, r.Cache.Status, r.Reasons)
	}
	if r.Cache.HalfDelta == nil || *r.Cache.HalfDelta < 0.14 {
		t.Errorf("half delta = %v, want ~0.15", r.Cache.HalfDelta)
	}
}

func TestAnalyzeGateMessagesUnconfirmed(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractUnconfirmed)
	if r.Status != GateInconclusive {
		t.Fatalf("status = %s (%v), want INCONCLUSIVE", r.Status, r.Reasons)
	}
}

func TestAnalyzeGateOutputTokens(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 850, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateInconclusive || !strings.Contains(strings.Join(r.Reasons, ";"), "completion") {
		t.Fatalf("short output: status/reasons = %s/%v, want INCONCLUSIVE completion reason", r.Status, r.Reasons)
	}

	r = gateReport(t, "6-16k")
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	samples[0].CompletionTokens = 0
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateInconclusive || r.CompletionMissing != 1 {
		t.Errorf("missing completion: status/missing = %s/%d, want INCONCLUSIVE/1", r.Status, r.CompletionMissing)
	}
}

func TestAnalyzeGateOutOfTier(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 0, 112)
	for i := 0; i < 100; i++ {
		samples = append(samples, gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second)))
	}
	for i := 0; i < 12; i++ {
		samples = append(samples, gateMetric(17000, 1000, 16000, 30*time.Second, base.Add(time.Duration(100+i)*time.Second)))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Valid != 100 || r.OutOfTier != 12 {
		t.Errorf("valid/out_of_tier = %d/%d, want 100/12", r.Valid, r.OutOfTier)
	}
	if r.TTFT.P50 != 100*time.Millisecond {
		t.Errorf("TTFT p50 = %s, want 100ms (out-of-tier excluded)", r.TTFT.P50)
	}
	if r.Status != GateInconclusive || !strings.Contains(strings.Join(r.Reasons, ";"), "out-of-tier") {
		t.Errorf("status/reasons = %s/%v, want INCONCLUSIVE out-of-tier", r.Status, r.Reasons)
	}
}

func TestAnalyzeGateExcludesInvalidSamples(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 0, 110)
	for i := 0; i < 100; i++ {
		samples = append(samples, gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second)))
	}
	for i := 0; i < 5; i++ {
		m := gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(100+i)*time.Second))
		m.Terminal = false
		samples = append(samples, m)
	}
	for i := 0; i < 5; i++ {
		m := gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(105+i)*time.Second))
		m.Err = errors.New("HTTP 500: boom")
		samples = append(samples, m)
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Valid != 100 || r.OutOfTier != 0 {
		t.Errorf("valid/out_of_tier = %d/%d, want 100/0", r.Valid, r.OutOfTier)
	}
	if r.Status != GatePass {
		t.Errorf("status = %s (%v), want PASS", r.Status, r.Reasons)
	}
}

func TestAnalyzeGate429OrShed(t *testing.T) {
	for _, tc := range []struct {
		name string
		mut  func(*GateTierReport)
	}{
		{"429", func(r *GateTierReport) { r.Steady.HTTP429 = 1 }},
		{"warmup shed", func(r *GateTierReport) { r.Warmup.Shed = 1 }},
	} {
		r := gateReport(t, "6-16k")
		base := time.Unix(0, 0)
		samples := make([]registry.Metrics, 100)
		for i := range samples {
			samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
		}
		tc.mut(&r)
		analyzeGate(&r, samples, registry.ContractInclusive)
		if r.Status != GateInconclusive || !strings.Contains(strings.Join(r.Reasons, ";"), "429") {
			t.Errorf("%s: status/reasons = %s/%v, want INCONCLUSIVE 429 reason", tc.name, r.Status, r.Reasons)
		}
	}
}

func TestAnalyzeGateInsufficientSamplesAndSteady(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 50)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateInconclusive || !strings.Contains(strings.Join(r.Reasons, ";"), "valid samples") {
		t.Errorf("short samples: status/reasons = %s/%v, want INCONCLUSIVE valid samples", r.Status, r.Reasons)
	}

	r = gateReport(t, "6-16k")
	samples = make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	r.Steady.Elapsed = 2 * time.Minute
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateInconclusive || !strings.Contains(strings.Join(r.Reasons, ";"), "steady") {
		t.Errorf("short steady: status/reasons = %s/%v, want INCONCLUSIVE steady", r.Status, r.Reasons)
	}
}

func TestAnalyzeGateP99(t *testing.T) {
	plan := PlanGateTier(gateTier(t, "6-16k"), GateLimits{JudgeP99: true})
	r := GateTierReport{CaseID: "chat:gate", Tier: plan.Tier, Plan: plan, Steady: GatePhaseStats{Elapsed: 5 * time.Minute}}
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 300)
	for i := range samples {
		ttft := 100 * time.Millisecond
		if i >= 290 {
			ttft = 20 * time.Second
		}
		samples[i] = gateMetric(10000, 1000, 9000, ttft, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	if r.Status != GateFail || r.P99OK == nil || *r.P99OK {
		t.Fatalf("p99: status/ok = %s/%v (%v), want FAIL and p99 not ok", r.Status, r.P99OK, r.Reasons)
	}
	if !strings.Contains(strings.Join(r.Reasons, ";"), "p99") {
		t.Errorf("reasons = %v, want p99 threshold failure", r.Reasons)
	}
}

func TestRunGateTierStopsWhenSteadyReady(t *testing.T) {
	plan := GateTierPlan{
		Tier:           gateTier(t, "lt6k"),
		Applicable:     true,
		SampleInput:    5400,
		RPM:            6000, // 100 req/s, 10ms interval
		MaxInFlight:    100,
		RequestTimeout: time.Second,
		Warmup:         25 * time.Millisecond,
		SteadyCap:      time.Second,
		MinValid:       3,
		MinSteady:      25 * time.Millisecond,
	}
	var mu sync.Mutex
	var prompts []registry.GatePrompt
	sc := &stubGateCase{id: "chat:gate", fn: func(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
		mu.Lock()
		prompts = append(prompts, p)
		mu.Unlock()
		return &registry.Metrics{
			TTFT: 100 * time.Millisecond, Total: time.Second,
			PromptTokens: 5400, CompletionTokens: 1000, CachedTokens: 5000,
			HitObserved: true, InputObserved: true, Terminal: true,
		}
	}}
	r := RunGateTier(context.Background(), sc, "m", plan, registry.ContractInclusive, nil)
	if r.Status != GatePass {
		t.Fatalf("status = %s (%v), want PASS", r.Status, r.Reasons)
	}
	if r.Warmup.Completed == 0 {
		t.Error("warmup ran no requests")
	}
	if r.Valid < 3 || r.Valid != r.Steady.Completed {
		t.Errorf("valid/steady completed = %d/%d, want >=3 and equal", r.Valid, r.Steady.Completed)
	}
	if r.Steady.Elapsed >= plan.SteadyCap {
		t.Errorf("steady elapsed = %s, want early stop well before cap %s", r.Steady.Elapsed, plan.SteadyCap)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != r.Warmup.Completed+r.Steady.Completed {
		t.Errorf("prompt calls = %d, want %d", len(prompts), r.Warmup.Completed+r.Steady.Completed)
	}
	prefix := prompts[0].Prefix
	seen := map[string]bool{}
	for _, p := range prompts {
		if p.Prefix != prefix {
			t.Error("gate requests used different prefixes in one tier")
		}
		if seen[p.Suffix] {
			t.Errorf("duplicate suffix %q", p.Suffix)
		}
		seen[p.Suffix] = true
	}
}

func TestRunGateTierNotApplicable(t *testing.T) {
	plan := PlanGateTier(gateTier(t, "128-256k"), GateLimits{ContextTokens: 128000})
	sc := &stubGateCase{id: "chat:gate", fn: func(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
		t.Error("RunGate called for a non-applicable tier")
		return &registry.Metrics{Err: errors.New("unexpected")}
	}}
	r := RunGateTier(context.Background(), sc, "m", plan, registry.ContractInclusive, nil)
	if r.Status != GateNotApplicable {
		t.Errorf("status = %s, want N/A", r.Status)
	}
}

func TestRunGatePhaseCountsErrors(t *testing.T) {
	sc := &stubGateCase{id: "chat:gate", fn: func(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
		return &registry.Metrics{Err: errors.New("HTTP 429: slow down")}
	}}
	rps := 200.0 // 5ms interval
	metrics, stats := runGatePhase(context.Background(), sc, "m",
		func() registry.GatePrompt { return registry.GatePrompt{} },
		rps, 50*time.Millisecond, 10, time.Second, nil, nil, nil)
	if stats.Sent == 0 || stats.Completed != stats.Sent || stats.Failed != stats.Sent {
		t.Errorf("stats = %+v, want completed/failed == sent > 0", stats)
	}
	if stats.HTTP429 != stats.Sent {
		t.Errorf("HTTP429 = %d, want %d", stats.HTTP429, stats.Sent)
	}
	if len(metrics) != stats.Completed {
		t.Errorf("metrics = %d, want %d", len(metrics), stats.Completed)
	}
}

func TestRunGatePhaseShed(t *testing.T) {
	sc := &stubGateCase{id: "chat:gate", fn: func(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
		time.Sleep(10 * time.Millisecond)
		return &registry.Metrics{Terminal: true, TTFT: time.Millisecond}
	}}
	_, stats := runGatePhase(context.Background(), sc, "m",
		func() registry.GatePrompt { return registry.GatePrompt{} },
		1000, 40*time.Millisecond, 1, time.Second, nil, nil, nil)
	if stats.Shed == 0 {
		t.Errorf("shed = 0, want > 0 when in-flight is capped at 1: %+v", stats)
	}
	if stats.Sent == 0 || stats.Completed == 0 {
		t.Errorf("stats = %+v, want some sent/completed", stats)
	}
}

func TestFormatGateReport(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	text := FormatGateReport(r)
	for _, want := range []string{"chat:gate", "tier=6-16k", "Valid: 100", "TTFT:", "Cache:", "stable", "Conclusion: PASS"} {
		if !strings.Contains(text, want) {
			t.Errorf("text report missing %q:\n%s", want, text)
		}
	}
	na := FormatGateReport(GateTierReport{CaseID: "chat:gate", Tier: gateTier(t, "128-256k"), Status: GateNotApplicable, Reasons: []string{"declared context too small"}})
	if !strings.Contains(na, "N/A") || !strings.Contains(na, "declared context too small") {
		t.Errorf("N/A report = %q", na)
	}
}

func TestGateJSONReport(t *testing.T) {
	r := gateReport(t, "6-16k")
	base := time.Unix(0, 0)
	samples := make([]registry.Metrics, 100)
	for i := range samples {
		samples[i] = gateMetric(10000, 1000, 9000, 100*time.Millisecond, base.Add(time.Duration(i)*time.Second))
	}
	analyzeGate(&r, samples, registry.ContractInclusive)
	j := r.GateJSON("m", "http://base", "chat")
	if j.Scenario != "gate" || j.Tier != "6-16k" || j.Status != "PASS" || j.Valid != 100 {
		t.Errorf("json identity = %+v", j)
	}
	if j.TTFT == nil || j.TTFT.P50 != 100 || j.CompletionTokens == nil || j.CompletionTokens.P50 != 1000 {
		t.Errorf("json stats = ttft %+v completion %+v", j.TTFT, j.CompletionTokens)
	}
	if j.Cache.Status != "stable" || j.Cache.TokenCoverage == nil {
		t.Errorf("json cache = %+v", j.Cache)
	}
	if !j.Thresholds.P50OK || !j.Thresholds.P90OK || j.Thresholds.P99Judged {
		t.Errorf("json thresholds = %+v", j.Thresholds)
	}
}

type stubGateCase struct {
	id string
	fn func(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics
}

func (s *stubGateCase) ID() string   { return s.id }
func (s *stubGateCase) Desc() string { return "stub gate" }
func (s *stubGateCase) RunGate(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
	return s.fn(ctx, model, p)
}
