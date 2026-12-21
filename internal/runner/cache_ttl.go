package runner

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// CacheTTLReport is the outcome of one cache TTL/eviction probe: prewarm,
// warm confirmation, an idle wait past the declared TTL, and an expiry probe.
type CacheTTLReport struct {
	CaseID            string
	WarmWait, TTLWait time.Duration
	Probes            []CacheProbeRecord
	Verdict           string // cache expired | cache retained | inconclusive
	Reasons           []string
	Failed            int
	Elapsed           time.Duration
	Started, Finished time.Time
}

func waitCacheTTL(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// RunCacheTTL runs the cache TTL/eviction sequence for one model and format:
// prewarm the cache, confirm a warm hit, wait ttlWait with no requests for the
// same prefix, then resend the prompt and check for a miss. A warm miss, a
// missing cache-hit field, or an errored probe makes the verdict inconclusive;
// a hit after the wait is "cache retained"; a miss after a confirmed warm hit
// is "cache expired".
func RunCacheTTL(ctx context.Context, cg registry.CacheGroupCase, model, format string, warmWait, ttlWait time.Duration, progress io.Writer) CacheTTLReport {
	start := time.Now()
	r := CacheTTLReport{CaseID: cg.ID(), WarmWait: warmWait, TTLWait: ttlWait}
	prompt := cases.CacheGroupPrompt(cases.CacheNamespace(), format, 0, "warm")
	runProbe := func(phase string) bool {
		if ctx.Err() != nil {
			return false
		}
		res := cg.RunProbe(ctx, model, registry.CacheProbe{Group: 0, Phase: phase, Branch: "warm", Prompt: prompt})
		rec := CacheProbeRecord{Group: 0, Phase: phase, Branch: "warm"}
		if res != nil {
			rec.InputTokens, rec.Cached, rec.CacheWrite = res.InputTokens, res.Cached, res.CacheWrite
			rec.HitObserved, rec.InputObserved = res.HitObserved, res.InputObserved
			rec.TTFB, rec.TTFT, rec.Total = res.TTFB, res.TTFT, res.Total
			rec.Err = res.Err
			rec.AssertOK = res.Err == nil && strings.TrimSpace(res.Content) == cases.CacheGroupAnswer
		}
		if rec.Err != nil {
			r.Failed++
		}
		r.Probes = append(r.Probes, rec)
		return true
	}
	wait := func(d time.Duration, label string) bool {
		if d <= 0 {
			return ctx.Err() == nil
		}
		if progress == nil {
			return waitCacheTTL(ctx, d)
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		timer := time.NewTimer(d)
		defer timer.Stop()
		start := time.Now()
		for {
			select {
			case <-ctx.Done():
				return false
			case <-timer.C:
				fmt.Fprint(progress, "\r\033[K")
				return true
			case now := <-ticker.C:
				elapsed := now.Sub(start)
				fmt.Fprintf(progress, "\r[cache-ttl] %s wait: %s elapsed, %s remaining",
					label, elapsed.Round(time.Second), (d - elapsed).Round(time.Second))
			}
		}
	}
	r.Started = start
	completed := runProbe("prewarm") && wait(warmWait, "warm") && runProbe("warm") &&
		wait(ttlWait, "ttl") && runProbe("after")
	r.Finished = time.Now()
	r.Elapsed = r.Finished.Sub(start)

	if !completed {
		reason := "run did not complete"
		if err := ctx.Err(); err != nil {
			reason += ": " + err.Error()
		}
		r.Reasons = append(r.Reasons, reason)
		r.Verdict = "inconclusive"
		return r
	}
	byPhase := map[string]CacheProbeRecord{}
	for _, p := range r.Probes {
		byPhase[p.Phase] = p
	}
	pre, okPre := byPhase["prewarm"]
	warm, okWarm := byPhase["warm"]
	after, okAfter := byPhase["after"]
	if !okPre || !okWarm || !okAfter {
		r.Reasons = append(r.Reasons, "missing probe phase")
		r.Verdict = "inconclusive"
		return r
	}
	if pre.Err != nil {
		r.Reasons = append(r.Reasons, "prewarm failed: "+pre.Err.Error())
	}
	if warm.Err != nil {
		r.Reasons = append(r.Reasons, "warm probe failed: "+warm.Err.Error())
	} else if !warm.HitObserved {
		r.Reasons = append(r.Reasons, "warm request did not report a cache-hit field")
	} else if warm.Cached == 0 {
		r.Reasons = append(r.Reasons, "warm request did not hit the cache")
	}
	if after.Err != nil {
		r.Reasons = append(r.Reasons, "after-wait probe failed: "+after.Err.Error())
	} else if !after.HitObserved {
		r.Reasons = append(r.Reasons, "after-wait request did not report a cache-hit field")
	}
	if len(r.Reasons) > 0 {
		r.Verdict = "inconclusive"
		return r
	}
	if after.Cached > 0 {
		r.Verdict = "cache retained"
	} else {
		r.Verdict = "cache expired"
	}
	return r
}

// FormatCacheTTLReport renders the TTL/eviction text report.
func FormatCacheTTLReport(r CacheTTLReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s  (design ttl, cache_wait=%s, ttl_wait=%s, %d probes, streamed)\n",
		r.CaseID, r.WarmWait, r.TTLWait, len(r.Probes))
	b.WriteString("    Phase    input  cached  write  hit observed  assert  Total\n")
	for _, p := range r.Probes {
		total := "-"
		if p.Total > 0 {
			total = p.Total.Round(time.Millisecond).String()
		}
		errText := ""
		if p.Err != nil {
			errText = "  error: " + p.Err.Error()
		}
		fmt.Fprintf(&b, "    %-8s %-6d %-7d %-6d %-13v %-7v %-8s%s\n",
			p.Phase, p.InputTokens, p.Cached, p.CacheWrite, p.HitObserved, p.AssertOK, total, errText)
	}
	fmt.Fprintf(&b, "    Verdict: %s\n", r.Verdict)
	if len(r.Reasons) > 0 {
		fmt.Fprintf(&b, "    Reasons: %s\n", strings.Join(r.Reasons, "; "))
	}
	fmt.Fprintf(&b, "    Failed: %d/%d\n", r.Failed, len(r.Probes))
	fmt.Fprintf(&b, "    Elapsed: %s\n", r.Elapsed.Round(100*time.Millisecond))
	return b.String()
}
