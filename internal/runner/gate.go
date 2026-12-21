package runner

import (
	"context"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// GateLimits are supplier-declared limits that adjust the TTFT gate tier
// parameters (standard appendix A.5.2). Zero values mean "not declared".
type GateLimits struct {
	ContextTokens int
	TPM           int
	RPM           int
	Concurrency   int
	JudgeP99      bool
}

// GateTierPlan is the resolved execution plan for one TTFT gate tier.
type GateTierPlan struct {
	Tier           cases.GateTier
	Applicable     bool
	Note           string
	SampleInput    int
	RPM            int
	MaxInFlight    int
	RequestTimeout time.Duration
	Warmup         time.Duration
	SteadyCap      time.Duration
	MinSteady      time.Duration
	MinValid       int
	JudgeP99       bool
}

// PlanGateTier resolves one tier's default parameters and declared-limit
// adjustments (onboarding standard appendix A.5.2).
func PlanGateTier(t cases.GateTier, l GateLimits) GateTierPlan {
	p := GateTierPlan{Tier: t, MinSteady: 5 * time.Minute, MinValid: 100, JudgeP99: l.JudgeP99}
	if l.JudgeP99 {
		p.MinValid = 300
	}
	sample := t.UpperTokens * 9 / 10
	if l.ContextTokens > 0 {
		if capped := (l.ContextTokens - 1000) * 9 / 10; capped < sample {
			sample = capped
		}
	}
	if sample <= 0 || sample < t.LowerTokens {
		p.Note = fmt.Sprintf("sample input %d below tier lower bound %d", sample, t.LowerTokens)
		return p
	}
	p.SampleInput = sample
	rpm := 800000 / (sample + 1000)
	if l.TPM > 0 && l.TPM < 1_000_000 {
		rpm = l.TPM * 8 / 10 / (sample + 1000)
	}
	if l.RPM > 0 && l.RPM < rpm {
		rpm = l.RPM * 8 / 10
	}
	if rpm <= 0 {
		p.Note = "target RPM computes to 0"
		return p
	}
	p90 := int(t.P90Limit.Seconds())
	inFlight := int(math.Ceil(1.5 * float64(rpm) / 60 * (float64(p90) + 50)))
	if l.Concurrency > 0 && l.Concurrency < inFlight {
		inFlight = l.Concurrency
		if clamped := l.Concurrency * 60 / (p90 + 50); clamped < rpm {
			rpm = clamped
		}
		if rpm <= 0 {
			p.Note = "target RPM computes to 0"
			return p
		}
	}
	p.RPM = rpm
	p.MaxInFlight = inFlight
	p.RequestTimeout = 4*t.P90Limit + 60*time.Second
	p.Warmup = 60 * time.Second
	if want := 3 * time.Minute / time.Duration(rpm); want > p.Warmup {
		p.Warmup = want
	}
	p.SteadyCap = 3 * time.Duration(p.MinValid) * time.Minute / time.Duration(rpm)
	if p.SteadyCap < p.MinSteady {
		p.SteadyCap = p.MinSteady
	}
	p.Applicable = true
	return p
}

// GateStatus is the per-tier conclusion of the TTFT gate scenario.
type GateStatus string

const (
	GatePass          GateStatus = "PASS"
	GateFail          GateStatus = "FAIL"
	GateInconclusive  GateStatus = "INCONCLUSIVE"
	GateNotApplicable GateStatus = "N/A"
)

// GatePhaseStats is one phase's request accounting (warmup or steady).
type GatePhaseStats struct {
	Sent       int
	Shed       int
	Completed  int
	Incomplete int
	Failed     int
	HTTP429    int
	HTTP5xx    int
	Elapsed    time.Duration
}

// GateCacheResult is the cache-hit-stability check of one tier's steady
// valid samples.
type GateCacheResult struct {
	Status             string // stable | no_cache_observed | inconclusive
	HitFieldObserved   int
	HitFieldMissing    int
	CachedTokensTotal  int64
	CoveragePairs      int
	CoverageMedian     *float64
	FirstHalfCoverage  *float64
	SecondHalfCoverage *float64
	HalfDelta          *float64
}

// GateTierReport is one tier's TTFT gate measurement and conclusion.
type GateTierReport struct {
	CaseID             string
	Tier               cases.GateTier
	Plan               GateTierPlan
	Warmup             GatePhaseStats
	Steady             GatePhaseStats
	Valid              int
	OutOfTier          int
	TTFT               Summary
	CompletionTokens   IntSummary
	CompletionObserved int
	CompletionMissing  int
	Cache              GateCacheResult
	P50OK              bool
	P90OK              bool
	P99OK              *bool
	Status             GateStatus
	Reasons            []string
}

// RunGateTier executes one tier: warmup (discarded), then steady until the
// valid-sample and steady-window conditions are met or the tier cap expires.
func RunGateTier(ctx context.Context, gc registry.GateCase, model string, plan GateTierPlan, contract registry.TotalInputContract, progress io.Writer) GateTierReport {
	r := GateTierReport{CaseID: gc.ID(), Tier: plan.Tier, Plan: plan}
	if !plan.Applicable {
		r.Status = GateNotApplicable
		if plan.Note != "" {
			r.Reasons = []string{plan.Note}
		}
		return r
	}
	prefix := cases.GatePrefix(plan.SampleInput)
	var seq atomic.Int64
	promptOf := func() registry.GatePrompt {
		n := int(seq.Add(1) - 1)
		return registry.GatePrompt{Prefix: prefix, Suffix: cases.GateSuffix(n)}
	}
	rps := float64(plan.RPM) / 60
	_, r.Warmup = runGatePhase(ctx, gc, model, promptOf, rps, plan.Warmup, plan.MaxInFlight, plan.RequestTimeout, nil, nil, progress)
	validFn := func(m registry.Metrics) bool { return gateSampleInBandValid(m, plan.Tier) }
	stop := func(valid int, elapsed time.Duration) bool {
		return elapsed >= plan.MinSteady && valid >= plan.MinValid
	}
	samples, steady := runGatePhase(ctx, gc, model, promptOf, rps, plan.SteadyCap, plan.MaxInFlight, plan.RequestTimeout, stop, validFn, progress)
	r.Steady = steady
	analyzeGate(&r, samples, contract)
	return r
}

// runGatePhase offers requests in open loop at rps until maxDuration expires
// or stop reports true. Requests still in flight at ctx cancellation are
// counted as incomplete. countValid feeds the live valid-sample count used by
// stop; stop is called with the current count.
func runGatePhase(ctx context.Context, gc registry.GateCase, model string, promptOf func() registry.GatePrompt, rps float64, maxDuration time.Duration, maxInFlight int, reqTimeout time.Duration, stop func(valid int, elapsed time.Duration) bool, countValid func(registry.Metrics) bool, progress io.Writer) ([]registry.Metrics, GatePhaseStats) {
	start := time.Now()
	interval := time.Duration(float64(time.Second) / rps)
	if interval <= 0 {
		interval = time.Millisecond
	}
	deadline := start.Add(maxDuration)
	var (
		mu       sync.Mutex
		metrics  []registry.Metrics
		inFlight int
		sent     int
		shed     int
		http429  int
		http5xx  int
		failed   int
		valid    int
		wg       sync.WaitGroup
	)
	done := make(chan struct{})
	if progress != nil {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case now := <-t.C:
					mu.Lock()
					fmt.Fprintf(progress, "\r[gate] %s elapsed %s sent %d valid %d in-flight %d",
						gc.ID(), now.Sub(start).Round(time.Second), sent, valid, inFlight)
					mu.Unlock()
				}
			}
		}()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
issue:
	for {
		select {
		case <-ctx.Done():
			break issue
		case now := <-ticker.C:
			mu.Lock()
			stopNow := stop != nil && stop(valid, now.Sub(start))
			mu.Unlock()
			if stopNow || now.After(deadline) {
				break issue
			}
			mu.Lock()
			if inFlight >= maxInFlight {
				shed++
				mu.Unlock()
				continue
			}
			sent++
			inFlight++
			mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
				m := runGateRequest(reqCtx, gc, model, promptOf())
				cancel()
				mu.Lock()
				metrics = append(metrics, *m)
				if m.Err != nil {
					failed++
					switch httpClass(m.Err) {
					case "429":
						http429++
					case "5xx":
						http5xx++
					}
				} else if countValid != nil && countValid(*m) {
					valid++
				}
				inFlight--
				mu.Unlock()
			}()
		}
	}
	close(done)
	drained := make(chan struct{})
	go func() { wg.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-ctx.Done():
	}
	mu.Lock()
	incomplete := inFlight
	samples := append([]registry.Metrics(nil), metrics...)
	stats := GatePhaseStats{
		Sent:       sent,
		Shed:       shed,
		Completed:  len(metrics),
		Incomplete: incomplete,
		Failed:     failed,
		HTTP429:    http429,
		HTTP5xx:    http5xx,
		Elapsed:    time.Since(start),
	}
	mu.Unlock()
	if progress != nil {
		fmt.Fprint(progress, "\r\033[K")
	}
	return samples, stats
}

func runGateRequest(ctx context.Context, gc registry.GateCase, model string, p registry.GatePrompt) *registry.Metrics {
	start := time.Now()
	m := gc.RunGate(ctx, model, p)
	if m.Started.IsZero() {
		m.Started = start
	}
	m.Content = ""
	return m
}

func gateSampleInBandValid(m registry.Metrics, tier cases.GateTier) bool {
	return m.Err == nil && m.Terminal && m.TTFT > 0 &&
		m.PromptTokens > 0 && m.PromptTokens >= tier.LowerTokens && m.PromptTokens < tier.UpperTokens
}

// analyzeGate computes one tier's statistics and conclusion from the steady
// phase samples (standard appendix A.5.1/A.5.2).
func analyzeGate(r *GateTierReport, samples []registry.Metrics, contract registry.TotalInputContract) {
	tier := r.Plan.Tier
	valid := make([]registry.Metrics, 0, len(samples))
	outOfTier := 0
	for _, m := range samples {
		if m.Err != nil || !m.Terminal || m.TTFT <= 0 {
			continue
		}
		if gateSampleInBandValid(m, tier) {
			valid = append(valid, m)
			continue
		}
		outOfTier++
	}
	r.Valid = len(valid)
	r.OutOfTier = outOfTier

	ttfts := make([]time.Duration, len(valid))
	for i, m := range valid {
		ttfts[i] = m.TTFT
	}
	r.TTFT = durationSummary(ttfts)

	var completion []int
	for _, m := range valid {
		if m.CompletionTokens > 0 {
			completion = append(completion, m.CompletionTokens)
		}
	}
	r.CompletionObserved = len(completion)
	r.CompletionMissing = len(valid) - len(completion)
	r.CompletionTokens = intSummary(completion)
	r.Cache = gateCacheStats(valid, contract)

	var fails, inconclusive []string
	if n429, nShed := r.Warmup.HTTP429+r.Steady.HTTP429, r.Warmup.Shed+r.Steady.Shed; n429+nShed > 0 {
		inconclusive = append(inconclusive, fmt.Sprintf("429 or shed observed (%d 429, %d shed); recheck the in-flight cap (capacity risk)", n429, nShed))
	}
	if r.Steady.Elapsed > 0 && r.Steady.Elapsed < r.Plan.MinSteady {
		inconclusive = append(inconclusive, fmt.Sprintf("steady window %s < %s", r.Steady.Elapsed.Round(time.Millisecond), r.Plan.MinSteady))
	}
	if r.Valid < r.Plan.MinValid {
		inconclusive = append(inconclusive, fmt.Sprintf("valid samples %d < %d", r.Valid, r.Plan.MinValid))
	}
	if total := r.Valid + r.OutOfTier; total > 0 && float64(r.OutOfTier) > 0.10*float64(total) {
		inconclusive = append(inconclusive, fmt.Sprintf("out-of-tier samples %d/%d > 10%%", r.OutOfTier, total))
	}
	switch r.Cache.Status {
	case "no_cache_observed":
		fails = append(fails, "claimed prefix-cache support but no cache hits observed")
	case "inconclusive":
		inconclusive = append(inconclusive, "cache hit stability not established")
	}
	if r.CompletionMissing > 0 {
		inconclusive = append(inconclusive, fmt.Sprintf("completion tokens missing for %d/%d valid samples", r.CompletionMissing, r.Valid))
	} else if r.CompletionObserved == 0 {
		inconclusive = append(inconclusive, "completion tokens not observed")
	} else if r.CompletionTokens.P50 < 900 {
		inconclusive = append(inconclusive, fmt.Sprintf("completion tokens p50 %d < 900", r.CompletionTokens.P50))
	}
	r.P50OK = r.Valid > 0 && r.TTFT.P50 < tier.P50Limit
	r.P90OK = r.Valid > 0 && r.TTFT.P90 < tier.P90Limit
	if r.Plan.JudgeP99 {
		ok := r.Valid > 0 && r.TTFT.P99 < tier.P99Limit
		r.P99OK = &ok
	}
	status := GatePass
	if len(fails) > 0 {
		status = GateFail
	} else if len(inconclusive) > 0 {
		status = GateInconclusive
	} else {
		if !r.P50OK {
			fails = append(fails, fmt.Sprintf("TTFT p50 %s >= %s", r.TTFT.P50.Round(time.Millisecond), tier.P50Limit))
		}
		if !r.P90OK {
			fails = append(fails, fmt.Sprintf("TTFT p90 %s >= %s", r.TTFT.P90.Round(time.Millisecond), tier.P90Limit))
		}
		if r.P99OK != nil && !*r.P99OK {
			fails = append(fails, fmt.Sprintf("TTFT p99 %s >= %s", r.TTFT.P99.Round(time.Millisecond), tier.P99Limit))
		}
		if len(fails) > 0 {
			status = GateFail
		}
	}
	r.Status = status
	r.Reasons = append(fails, inconclusive...)
}

// gateCacheStats checks hit-field observation, per-request token coverage and
// stability across the two halves of the steady window.
func gateCacheStats(valid []registry.Metrics, contract registry.TotalInputContract) GateCacheResult {
	res := GateCacheResult{Status: "inconclusive"}
	if len(valid) == 0 {
		return res
	}
	for _, m := range valid {
		if m.HitObserved {
			res.HitFieldObserved++
			res.CachedTokensTotal += int64(m.CachedTokens)
		}
	}
	res.HitFieldMissing = len(valid) - res.HitFieldObserved
	if res.HitFieldObserved == 0 {
		return res
	}
	if res.CachedTokensTotal == 0 {
		res.Status = "no_cache_observed"
		return res
	}
	if contract == registry.ContractUnconfirmed {
		return res
	}
	if res.HitFieldObserved*100 < len(valid)*95 {
		return res
	}
	type pair struct {
		started time.Time
		cov     float64
	}
	pairs := make([]pair, 0, len(valid))
	for _, m := range valid {
		if !m.HitObserved || !m.InputObserved {
			continue
		}
		total := m.PromptTokens
		if contract == registry.ContractExclusive {
			total = m.PromptTokens + m.CachedTokens + m.CacheWriteTokens
		}
		if total <= 0 {
			continue
		}
		pairs = append(pairs, pair{started: m.Started, cov: float64(m.CachedTokens) / float64(total)})
	}
	if len(pairs) == 0 {
		return res
	}
	res.CoveragePairs = len(pairs)
	covs := make([]float64, len(pairs))
	for i, p := range pairs {
		covs[i] = p.cov
	}
	median := medianFloat(covs)
	res.CoverageMedian = &median
	if median < 0.80 {
		return res
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].started.Before(pairs[j].started) })
	mid := len(pairs) / 2
	if mid == 0 {
		return res
	}
	first := make([]float64, mid)
	for i := 0; i < mid; i++ {
		first[i] = pairs[i].cov
	}
	second := make([]float64, len(pairs)-mid)
	for i := mid; i < len(pairs); i++ {
		second[i-mid] = pairs[i].cov
	}
	fm, sm := medianFloat(first), medianFloat(second)
	delta := math.Abs(fm - sm)
	res.FirstHalfCoverage = &fm
	res.SecondHalfCoverage = &sm
	res.HalfDelta = &delta
	if delta > 0.10 {
		return res
	}
	res.Status = "stable"
	return res
}

func medianFloat(vals []float64) float64 {
	sorted := append([]float64(nil), vals...)
	sort.Float64s(sorted)
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// FormatGateReport renders one tier's text report.
func FormatGateReport(r GateTierReport) string {
	var b strings.Builder
	if r.Status == GateNotApplicable {
		fmt.Fprintf(&b, "  %s  tier=%s  N/A", r.CaseID, r.Tier.Name)
		if len(r.Reasons) > 0 {
			fmt.Fprintf(&b, " (%s)", r.Reasons[0])
		}
		fmt.Fprintln(&b)
		return b.String()
	}
	fmt.Fprintf(&b, "  %s  tier=%s  sample_input=%d rpm=%d max_in_flight=%d timeout=%s warmup=%s steady_cap=%s min_valid=%d\n",
		r.CaseID, r.Tier.Name, r.Plan.SampleInput, r.Plan.RPM, r.Plan.MaxInFlight,
		r.Plan.RequestTimeout, r.Plan.Warmup.Round(time.Second), r.Plan.SteadyCap.Round(time.Second), r.Plan.MinValid)
	fmt.Fprintf(&b, "    warmup: sent=%d shed=%d completed=%d failed=%d 429=%d 5xx=%d (%s)\n",
		r.Warmup.Sent, r.Warmup.Shed, r.Warmup.Completed, r.Warmup.Failed,
		r.Warmup.HTTP429, r.Warmup.HTTP5xx, r.Warmup.Elapsed.Round(time.Millisecond))
	fmt.Fprintf(&b, "    steady: sent=%d shed=%d completed=%d incomplete=%d failed=%d 429=%d 5xx=%d (%s)\n",
		r.Steady.Sent, r.Steady.Shed, r.Steady.Completed, r.Steady.Incomplete, r.Steady.Failed,
		r.Steady.HTTP429, r.Steady.HTTP5xx, r.Steady.Elapsed.Round(time.Millisecond))
	fmt.Fprintf(&b, "    Valid: %d in-band steady samples  out_of_tier=%d\n", r.Valid, r.OutOfTier)
	fmt.Fprintf(&b, "    TTFT:  %s\n", FormatSummary(r.TTFT))
	fmt.Fprintf(&b, "    Completion tokens: %s  observed=%d/%d\n",
		FormatIntSummary(r.CompletionTokens), r.CompletionObserved, r.Valid)
	fmt.Fprintf(&b, "    Cache: observed=%d/%d coverage_p50=%s halves=%s/%s delta=%s verdict=%s\n",
		r.Cache.HitFieldObserved, r.Valid, formatPctPtr(r.Cache.CoverageMedian),
		formatPctPtr(r.Cache.FirstHalfCoverage), formatPctPtr(r.Cache.SecondHalfCoverage),
		formatPPPtr(r.Cache.HalfDelta), r.Cache.Status)
	if r.Valid == 0 {
		fmt.Fprintln(&b, "    Standard min: not evaluated (no valid samples)")
	} else {
		fmt.Fprintf(&b, "    Standard min: %s\n", gateThresholdLine(r))
	}
	fmt.Fprintf(&b, "    Conclusion: %s\n", r.Status)
	for _, reason := range r.Reasons {
		fmt.Fprintf(&b, "      reason: %s\n", reason)
	}
	return b.String()
}

func gateThresholdLine(r GateTierReport) string {
	part := func(name string, got, limit time.Duration, ok bool) string {
		verdict := "PASS"
		if !ok {
			verdict = "FAIL"
		}
		return fmt.Sprintf("%s %s<%s %s", name, got.Round(time.Millisecond), limit, verdict)
	}
	parts := []string{
		part("p50", r.TTFT.P50, r.Tier.P50Limit, r.P50OK),
		part("p90", r.TTFT.P90, r.Tier.P90Limit, r.P90OK),
	}
	if r.P99OK != nil {
		parts = append(parts, part("p99", r.TTFT.P99, r.Tier.P99Limit, *r.P99OK))
	} else {
		parts = append(parts, "p99 not judged")
	}
	return strings.Join(parts, "  ")
}

func formatPctPtr(p *float64) string {
	if p == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", 100**p)
}

func formatPPPtr(p *float64) string {
	if p == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1fpp", 100**p)
}
