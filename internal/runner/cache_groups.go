package runner

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// CacheProbeRecord is one groups-design probe observation.
type CacheProbeRecord struct {
	Group             int
	Phase             string
	Branch            string
	InputTokens       int
	Cached            int
	CacheWrite        int
	HitObserved       bool
	InputObserved     bool
	AssertOK          bool
	TTFB, TTFT, Total time.Duration
	Err               error
}

// CachePhaseReport aggregates one phase across groups.
type CachePhaseReport struct {
	Phase                            string
	Requests                         int
	HitObserved                      int
	HitMissing                       int
	HitRequests                      int
	RequestHitRate                   float64
	TokenCoverage                    *float64
	TokenCoveragePairs               int
	AssertPassed                     int
	TTFB, TTFT, Total                Summary
	ValidTTFB, ValidTTFT, ValidTotal int
}

// CacheGroupsReport is the aggregated outcome of one groups-design run.
type CacheGroupsReport struct {
	CaseID             string
	TotalInputContract registry.TotalInputContract
	Groups             int
	Phases             []CachePhaseReport
	Probes             []CacheProbeRecord
	IndependentGroups  int
	PairedGroups       int
	WarmMinusColdTTFT  *time.Duration
	ColdPollution      int
	Failed             int
	AssertionChecked   int
	AssertionPassed    int
	Verdict            string
	Elapsed            time.Duration
	Started, Finished  time.Time
}

// cacheProbeTotal derives a probe's total input tokens under contract.
func cacheProbeTotal(p CacheProbeRecord, contract registry.TotalInputContract) (int, bool) {
	if !p.InputObserved {
		return 0, false
	}
	switch contract {
	case registry.ContractInclusive:
		return p.InputTokens, true
	case registry.ContractExclusive:
		if !p.HitObserved {
			return 0, false
		}
		return p.InputTokens + p.Cached + p.CacheWrite, true
	default:
		return 0, false
	}
}

// medianDuration returns the median of d (average of the two middle values for
// an even count).
func medianDuration(d []time.Duration) time.Duration {
	sorted := make([]time.Duration, len(d))
	copy(sorted, d)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

func cacheProbeProgressLine(elapsed time.Duration, done, total int) string {
	return fmt.Sprintf("[cache] elapsed %s, %d/%d probes completed", elapsed.Round(time.Second), done, total)
}

// RunCacheGroups runs one groups-design cache measurement sequentially.
func RunCacheGroups(ctx context.Context, cc registry.CacheGroupCase, model, format string, groups int, wait time.Duration, contract registry.TotalInputContract, progress io.Writer) CacheGroupsReport {
	start := time.Now()
	plan := cases.CacheGroupPlan(format, groups, cases.CacheNamespace())
	var done atomic.Int32
	doneCh := make(chan struct{})
	defer close(doneCh)
	if progress != nil {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-doneCh:
					return
				case now := <-t.C:
					fmt.Fprintf(progress, "\r%s", cacheProbeProgressLine(now.Sub(start), int(done.Load()), len(plan)))
				}
			}
		}()
	}
	r := CacheGroupsReport{
		CaseID:             cc.ID(),
		TotalInputContract: contract,
		Groups:             groups,
		IndependentGroups:  groups,
	}
	ctxDone := false
	for _, probe := range plan {
		if ctx.Err() != nil {
			break
		}
		res := cc.RunProbe(ctx, model, probe)
		rec := CacheProbeRecord{Group: probe.Group, Phase: probe.Phase, Branch: probe.Branch}
		if res != nil {
			rec.InputTokens, rec.Cached, rec.CacheWrite = res.InputTokens, res.Cached, res.CacheWrite
			rec.HitObserved, rec.InputObserved = res.HitObserved, res.InputObserved
			rec.TTFB, rec.TTFT, rec.Total = res.TTFB, res.TTFT, res.Total
			rec.Err = res.Err
			rec.AssertOK = res.Err == nil && strings.TrimSpace(res.Content) == cases.CacheGroupAnswer
		}
		r.Probes = append(r.Probes, rec)
		done.Add(1)
		if probe.Phase == "prewarm" && wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				ctxDone = true
			case <-timer.C:
			}
			if ctxDone {
				break
			}
		}
	}
	if progress != nil {
		fmt.Fprint(progress, "\r\033[K")
	}
	r.Finished = time.Now()
	r.Elapsed = r.Finished.Sub(start)
	r.Started = start

	phaseOrder := []string{"prewarm", "warm1", "cold", "warm2"}
	for _, phase := range phaseOrder {
		ph := CachePhaseReport{Phase: phase}
		var ttfb, ttft, total []time.Duration
		var pairCached, pairTotal int64
		for _, rec := range r.Probes {
			if rec.Phase != phase {
				continue
			}
			ph.Requests++
			if rec.HitObserved {
				ph.HitObserved++
				if rec.Cached > 0 {
					ph.HitRequests++
				}
			} else {
				ph.HitMissing++
			}
			if rec.AssertOK {
				ph.AssertPassed++
			}
			if rec.TTFB > 0 {
				ttfb = append(ttfb, rec.TTFB)
				ph.ValidTTFB++
			}
			if rec.TTFT > 0 {
				ttft = append(ttft, rec.TTFT)
				ph.ValidTTFT++
			}
			if rec.Total > 0 {
				total = append(total, rec.Total)
				ph.ValidTotal++
			}
			if totalTok, known := cacheProbeTotal(rec, contract); known && rec.HitObserved && rec.InputObserved {
				ph.TokenCoveragePairs++
				pairCached += int64(rec.Cached)
				pairTotal += int64(totalTok)
			}
		}
		if ph.HitObserved > 0 {
			ph.RequestHitRate = float64(ph.HitRequests) / float64(ph.HitObserved)
		}
		if ph.TokenCoveragePairs > 0 && pairTotal > 0 {
			cov := float64(pairCached) / float64(pairTotal)
			ph.TokenCoverage = &cov
		}
		ph.TTFB = durationSummary(ttfb)
		ph.TTFT = durationSummary(ttft)
		ph.Total = durationSummary(total)
		r.Phases = append(r.Phases, ph)
	}

	// Per-group warm-vs-cold TTFT pairing: only complete triples enter.
	byGroup := map[int]map[string]CacheProbeRecord{}
	for _, rec := range r.Probes {
		if byGroup[rec.Group] == nil {
			byGroup[rec.Group] = map[string]CacheProbeRecord{}
		}
		byGroup[rec.Group][rec.Phase] = rec
	}
	var deltas []time.Duration
	for g := 0; g < groups; g++ {
		phases := byGroup[g]
		w1, ok1 := phases["warm1"]
		c, okc := phases["cold"]
		w2, ok2 := phases["warm2"]
		if !ok1 || !okc || !ok2 {
			continue
		}
		if w1.TTFT <= 0 || c.TTFT <= 0 || w2.TTFT <= 0 {
			continue
		}
		deltas = append(deltas, (w1.TTFT+w2.TTFT)/2-c.TTFT)
	}
	r.PairedGroups = len(deltas)
	if r.PairedGroups > 0 {
		med := medianDuration(deltas)
		r.WarmMinusColdTTFT = &med
	}

	var warmHit, warmObserved bool
	for _, rec := range r.Probes {
		if rec.Err != nil {
			r.Failed++
		}
		if rec.AssertOK {
			r.AssertionPassed++
		}
		if rec.Phase == "cold" && rec.Cached > 0 {
			r.ColdPollution++
		}
		if rec.Phase != "warm1" && rec.Phase != "warm2" {
			continue
		}
		if rec.HitObserved {
			warmObserved = true
			if rec.Cached > 0 {
				warmHit = true
			}
		}
	}
	r.AssertionChecked = len(r.Probes)
	switch {
	case warmHit:
		r.Verdict = "cache observed"
	case warmObserved:
		r.Verdict = "no cache observed"
	default:
		r.Verdict = "inconclusive"
	}
	return r
}

// FormatCacheGroupsReport renders the groups-design text report.
func FormatCacheGroupsReport(r CacheGroupsReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s  (%d groups x 4 phases = %d requests, streamed)\n", r.CaseID, r.Groups, len(r.Probes))
	fmt.Fprintf(&b, "    Total input contract: %s\n", r.TotalInputContract)
	b.WriteString("    Phase    reqs  hit obs/miss  hits  req hit%  token cov  TTFT p50  Total p50\n")
	for _, ph := range r.Phases {
		cov := "n/a"
		if ph.TokenCoverage != nil {
			cov = fmt.Sprintf("%.1f%%", 100**ph.TokenCoverage)
		}
		ttft := "-"
		if ph.TTFT.P50 > 0 {
			ttft = ph.TTFT.P50.Round(time.Millisecond).String()
		}
		total := "-"
		if ph.Total.P50 > 0 {
			total = ph.Total.P50.Round(time.Millisecond).String()
		}
		fmt.Fprintf(&b, "    %-8s %-5d %d/%-10d %-5d %6.1f%% %9s %9s %9s\n",
			ph.Phase, ph.Requests, ph.HitObserved, ph.HitMissing, ph.HitRequests,
			100*ph.RequestHitRate, cov, ttft, total)
	}
	if r.PairedGroups > 0 && r.WarmMinusColdTTFT != nil {
		fmt.Fprintf(&b, "    Warm-vs-cold TTFT: median %s over %d/%d paired groups\n",
			r.WarmMinusColdTTFT.Round(time.Millisecond), r.PairedGroups, r.IndependentGroups)
	}
	if r.ColdPollution > 0 {
		fmt.Fprintf(&b, "    Cold pollution: %d (cold-phase cache hits; treat as pollution)\n", r.ColdPollution)
	} else {
		fmt.Fprintf(&b, "    Cold pollution: %d\n", r.ColdPollution)
	}
	fmt.Fprintf(&b, "    Assertion: %d/%d\n", r.AssertionPassed, r.AssertionChecked)
	fmt.Fprintf(&b, "    Verdict: %s\n", r.Verdict)
	fmt.Fprintf(&b, "    Failed: %d/%d\n", r.Failed, len(r.Probes))
	fmt.Fprintf(&b, "    Elapsed: %s\n", r.Elapsed.Round(100*time.Millisecond))
	return b.String()
}
