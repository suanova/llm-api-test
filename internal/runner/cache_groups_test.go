package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/registry"
)

type stubGroupCase struct {
	fn func(probe registry.CacheProbe) *registry.CacheProbeResult
}

func (*stubGroupCase) ID() string   { return "chat:cache-groups" }
func (*stubGroupCase) Desc() string { return "stub groups" }
func (s *stubGroupCase) RunProbe(_ context.Context, _ string, probe registry.CacheProbe) *registry.CacheProbeResult {
	return s.fn(probe)
}

func probeOK(cached int, ttft, total time.Duration) *registry.CacheProbeResult {
	return &registry.CacheProbeResult{
		InputTokens: 1000, Cached: cached, HitObserved: true, InputObserved: true,
		Content: "CACHE_OK", TTFB: ttft / 2, TTFT: ttft, Total: total,
	}
}

func TestRunCacheGroupsAggregation(t *testing.T) {
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		switch p.Phase {
		case "warm1", "warm2":
			return probeOK(980, 200*time.Millisecond, 300*time.Millisecond)
		case "cold":
			return probeOK(0, 1200*time.Millisecond, 1300*time.Millisecond)
		default:
			return probeOK(0, 1100*time.Millisecond, 1200*time.Millisecond)
		}
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "chat", 2, 0, registry.ContractInclusive, nil)
	if r.Groups != 2 || r.IndependentGroups != 2 || r.PairedGroups != 2 {
		t.Errorf("groups = %d/%d/%d, want 2/2/2", r.Groups, r.IndependentGroups, r.PairedGroups)
	}
	if len(r.Phases) != 4 {
		t.Fatalf("phases = %d, want 4", len(r.Phases))
	}
	wantOrder := []string{"prewarm", "warm1", "cold", "warm2"}
	for i, ph := range r.Phases {
		if ph.Phase != wantOrder[i] {
			t.Errorf("phase[%d] = %q, want %q", i, ph.Phase, wantOrder[i])
		}
		if ph.Requests != 2 {
			t.Errorf("phase %s requests = %d, want 2", ph.Phase, ph.Requests)
		}
	}
	warm1 := r.Phases[1]
	if warm1.HitObserved != 2 || warm1.HitMissing != 0 || warm1.HitRequests != 2 {
		t.Errorf("warm1 observed/missing/hits = %d/%d/%d, want 2/0/2", warm1.HitObserved, warm1.HitMissing, warm1.HitRequests)
	}
	if warm1.RequestHitRate != 1.0 || warm1.TokenCoverage == nil || *warm1.TokenCoverage != 0.98 {
		t.Errorf("warm1 rate/coverage = %v/%v, want 1.0/0.98", warm1.RequestHitRate, warm1.TokenCoverage)
	}
	cold := r.Phases[2]
	if cold.HitRequests != 0 || cold.RequestHitRate != 0 {
		t.Errorf("cold hits/rate = %d/%v, want 0/0", cold.HitRequests, cold.RequestHitRate)
	}
	if r.WarmMinusColdTTFT == nil || *r.WarmMinusColdTTFT != -1000*time.Millisecond {
		t.Errorf("WarmMinusColdTTFT = %v, want -1000ms", r.WarmMinusColdTTFT)
	}
	if r.ColdPollution != 0 || r.Failed != 0 || r.AssertionChecked != 8 || r.AssertionPassed != 8 {
		t.Errorf("pollution/failed/assertion = %d/%d/%d/%d", r.ColdPollution, r.Failed, r.AssertionChecked, r.AssertionPassed)
	}
	if r.Verdict != "cache observed" {
		t.Errorf("verdict = %q, want cache observed", r.Verdict)
	}
	out := FormatCacheGroupsReport(r)
	for _, want := range []string{
		"chat:cache-groups", "8 requests", "prewarm", "warm1", "cold", "warm2",
		"Warm-vs-cold TTFT: median -1s over 2/2 paired groups",
		"Cold pollution: 0", "Assertion: 8/8", "Verdict: cache observed", "Failed: 0/8",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
	j := r.CacheGroupsJSON("m", "http://x", "chat")
	if j.Design != "groups" || j.Groups != 2 || len(j.Phases) != 4 || len(j.Probes) != 8 {
		t.Errorf("JSON metadata wrong: %+v", j)
	}
	if j.PairedGroups != 2 || j.WarmMinusColdTTFTMS == nil || *j.WarmMinusColdTTFTMS != -1000 {
		t.Errorf("JSON pairing = %d/%v, want 2/-1000", j.PairedGroups, j.WarmMinusColdTTFTMS)
	}
	if j.Assertion == nil || j.Assertion.Checked != 8 || j.Assertion.Passed != 8 {
		t.Errorf("JSON assertion = %+v", j.Assertion)
	}
}

func TestRunCacheGroupsIncompletePairsAndPollution(t *testing.T) {
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		switch p.Phase {
		case "cold":
			return probeOK(100, 1200*time.Millisecond, 1300*time.Millisecond) // pollution
		case "warm2":
			res := probeOK(980, 0, 300*time.Millisecond)
			res.HitObserved = false
			return res
		default:
			return probeOK(980, 200*time.Millisecond, 300*time.Millisecond)
		}
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "chat", 1, 0, registry.ContractInclusive, nil)
	if r.PairedGroups != 0 || r.WarmMinusColdTTFT != nil {
		t.Errorf("paired = %d/%v, want 0/nil when a triple member lacks TTFT", r.PairedGroups, r.WarmMinusColdTTFT)
	}
	if r.ColdPollution != 1 {
		t.Errorf("ColdPollution = %d, want 1", r.ColdPollution)
	}
	out := FormatCacheGroupsReport(r)
	if !strings.Contains(out, "Cold pollution: 1") {
		t.Errorf("report missing pollution count:\n%s", out)
	}
}

func TestRunCacheGroupsVerdictAndFailures(t *testing.T) {
	// No warm hit field observed -> inconclusive; a failed probe with partial
	// observations still counts in its phase.
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		switch p.Phase {
		case "warm1":
			res := probeOK(0, 200*time.Millisecond, 300*time.Millisecond)
			res.HitObserved = false
			return res
		case "warm2":
			return &registry.CacheProbeResult{Err: errors.New("boom"), TTFT: 250 * time.Millisecond}
		default:
			return probeOK(0, 1200*time.Millisecond, 1300*time.Millisecond)
		}
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "chat", 1, 0, registry.ContractInclusive, nil)
	if r.Verdict != "inconclusive" {
		t.Errorf("verdict = %q, want inconclusive", r.Verdict)
	}
	if r.Failed != 1 || r.AssertionChecked != 4 || r.AssertionPassed != 3 {
		t.Errorf("failed/assertion = %d/%d/%d, want 1/4/3", r.Failed, r.AssertionChecked, r.AssertionPassed)
	}
	if r.Phases[3].TTFT.P50 != 250*time.Millisecond {
		t.Errorf("warm2 TTFT p50 = %v, want partial failed observation 250ms included", r.Phases[3].TTFT.P50)
	}
}

func TestRunCacheGroupsTokenCoverageContracts(t *testing.T) {
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		res := &registry.CacheProbeResult{
			InputTokens: 100, Cached: 450, CacheWrite: 0, HitObserved: true, InputObserved: true,
			Content: "CACHE_OK", TTFT: 200 * time.Millisecond, Total: 300 * time.Millisecond,
		}
		if p.Phase == "prewarm" {
			res.Cached, res.CacheWrite = 0, 400
		}
		if p.Phase == "cold" {
			res.Cached = 0
		}
		return res
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "messages", 1, 0, registry.ContractUnconfirmed, nil)
	for _, ph := range r.Phases {
		if ph.TokenCoverage != nil || ph.TokenCoveragePairs != 0 {
			t.Errorf("%s coverage = %v/%d, want nil/0 for unconfirmed", ph.Phase, ph.TokenCoverage, ph.TokenCoveragePairs)
		}
	}
	r = RunCacheGroups(context.Background(), cc, "m", "messages", 1, 0, registry.ContractExclusive, nil)
	warm1 := r.Phases[1]
	// 100 + 450 + 0 = 550 total; 450/550.
	if warm1.TokenCoverage == nil || *warm1.TokenCoverage < 0.81 || *warm1.TokenCoverage > 0.82 {
		t.Errorf("exclusive warm1 coverage = %v, want ~0.818", warm1.TokenCoverage)
	}
	b, err := json.Marshal(r.CacheGroupsJSON("m", "http://x", "messages"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"total_input_contract":"exclusive"`) {
		t.Errorf("JSON missing contract: %s", b)
	}
}
