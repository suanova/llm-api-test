package runner

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"llm-api-test/internal/registry"
)

// CacheReport is the aggregated outcome of one cache session.
type CacheReport struct {
	CaseID             string
	TotalInputContract registry.TotalInputContract
	Turns              []registry.CacheTurn

	HitObserved    int
	HitMissing     int
	WarmObserved   int
	ColdTurnHit    bool
	TokenPairs     int
	WarmTokenPairs int

	SessionHitRate    *float64
	WarmHitRate       *float64
	RequestLevelHit   float64
	CachedTokensTotal int64
	PairCachedTokens  int64 // Σ Cached over valid pairs (token-rate numerator)
	InputTokensTotal  int64
	PromptTokensTotal int64
	WarmTurns         int
	WarmHits          int
	ColdTotal         time.Duration
	WarmTotalP50      time.Duration
	FailedTurns       int
	Verdict           string // cache observed | no cache observed | inconclusive
}

// cacheTurnTotal derives the turn's total prompt tokens under contract.
func cacheTurnTotal(t registry.CacheTurn, contract registry.TotalInputContract) (int, bool) {
	if !t.InputObserved {
		return 0, false
	}
	switch contract {
	case registry.ContractInclusive:
		return t.InputTokens, true
	case registry.ContractExclusive:
		if !t.HitObserved {
			return 0, false
		}
		return t.InputTokens + t.Cached + t.CacheWrite, true
	default:
		return 0, false
	}
}

// RunCache runs one cache session and aggregates the per-turn observations
// under the protocol's total-input contract. When progress is non-nil, a live
// status line (see cacheProgressLine) is written to it and cleared when done.
func RunCache(ctx context.Context, cc registry.CacheCase, model string, turns int, contract registry.TotalInputContract, progress io.Writer) CacheReport {
	var done atomic.Int32
	start := time.Now()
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
					fmt.Fprintf(progress, "\r%s", cacheProgressLine(now.Sub(start), int(done.Load()), turns))
				}
			}
		}()
	}
	obs := cc.RunSession(ctx, model, turns, func(n int) { done.Store(int32(n)) })
	if progress != nil {
		fmt.Fprint(progress, "\r\033[K") // clear the live status line
	}
	r := CacheReport{CaseID: cc.ID(), TotalInputContract: contract, Turns: obs}
	var warmTotals []time.Duration
	var pairCached, pairTotal, warmPairCached, warmPairTotal int64
	for _, t := range obs {
		if t.Err != nil {
			r.FailedTurns++
			continue
		}
		if t.HitObserved {
			r.HitObserved++
			r.CachedTokensTotal += int64(t.Cached)
		} else {
			r.HitMissing++
		}
		if t.InputObserved {
			r.InputTokensTotal += int64(t.InputTokens)
		}
		total, known := cacheTurnTotal(t, contract)
		validPair := known && t.HitObserved && t.InputObserved
		if validPair {
			r.TokenPairs++
			pairCached += int64(t.Cached)
			pairTotal += int64(total)
			r.PairCachedTokens += int64(t.Cached)
			r.PromptTokensTotal += int64(total)
		}
		if t.Turn == 1 {
			r.ColdTotal = t.Total
			r.ColdTurnHit = t.Cached > 0
			continue
		}
		r.WarmTurns++
		warmTotals = append(warmTotals, t.Total)
		if t.HitObserved {
			r.WarmObserved++
			if t.Cached > 0 {
				r.WarmHits++
			}
		}
		if validPair {
			r.WarmTokenPairs++
			warmPairCached += int64(t.Cached)
			warmPairTotal += int64(total)
		}
	}
	if r.WarmTurns > 0 {
		r.WarmTotalP50 = durationSummary(warmTotals).P50
	}
	if r.WarmObserved > 0 {
		r.RequestLevelHit = float64(r.WarmHits) / float64(r.WarmObserved)
	}
	if r.TokenPairs > 0 && pairTotal > 0 {
		rate := float64(pairCached) / float64(pairTotal)
		r.SessionHitRate = &rate
	}
	if r.WarmTokenPairs > 0 && warmPairTotal > 0 {
		rate := float64(warmPairCached) / float64(warmPairTotal)
		r.WarmHitRate = &rate
	}
	r.Verdict = cacheVerdict(r)
	return r
}

// cacheProgressLine is the live status line printed while a cache session runs.
func cacheProgressLine(elapsed time.Duration, done, total int) string {
	return fmt.Sprintf("[cache] elapsed %s, %d/%d turns completed",
		elapsed.Round(time.Second), done, total)
}

// cacheVerdict classifies the session outcome (design.md "Verdicts").
func cacheVerdict(r CacheReport) string {
	if r.WarmHits > 0 {
		return "cache observed"
	}
	if r.WarmObserved == 0 {
		return "inconclusive"
	}
	if r.FailedTurns == 0 {
		return "no cache observed"
	}
	return "inconclusive"
}

// FormatCacheReport renders the text report (design.md "cache").
func FormatCacheReport(r CacheReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s  (%d turns, non-streamed)\n", r.CaseID, len(r.Turns))
	fmt.Fprintf(&b, "    Total input contract: %s\n", r.TotalInputContract)
	if r.TotalInputContract == registry.ContractUnconfirmed {
		b.WriteString("    Turn  input  cached  written  total\n")
		for _, t := range r.Turns {
			if t.Err != nil {
				fmt.Fprintf(&b, "    %d    error: %v\n", t.Turn, t.Err)
				continue
			}
			input := "-"
			if t.InputObserved {
				input = strconv.Itoa(t.InputTokens)
			}
			cached, written := "-", "-"
			if t.HitObserved {
				cached, written = strconv.Itoa(t.Cached), strconv.Itoa(t.CacheWrite)
			}
			fmt.Fprintf(&b, "    %-4d %-6s %-7s %-8s %8s\n",
				t.Turn, input, cached, written, t.Total.Round(time.Millisecond))
		}
	} else {
		b.WriteString("    Turn  prompt  cached  written  miss  read%   total\n")
		for _, t := range r.Turns {
			if t.Err != nil {
				fmt.Fprintf(&b, "    %d    error: %v\n", t.Turn, t.Err)
				continue
			}
			total, known := cacheTurnTotal(t, r.TotalInputContract)
			prompt := "-"
			if known {
				prompt = strconv.Itoa(total)
			}
			cached, written := "-", "-"
			if t.HitObserved {
				cached, written = strconv.Itoa(t.Cached), strconv.Itoa(t.CacheWrite)
			}
			miss, readPct := "-", "-"
			if known && t.HitObserved && t.InputObserved {
				miss = strconv.Itoa(total - t.Cached - t.CacheWrite)
				if total > 0 {
					readPct = fmt.Sprintf("%.1f%%", 100*float64(t.Cached)/float64(total))
				}
			}
			fmt.Fprintf(&b, "    %-4d %-7s %-7s %-8s %-5s %6s %8s\n",
				t.Turn, prompt, cached, written, miss, readPct, t.Total.Round(time.Millisecond))
		}
	}
	if r.SessionHitRate != nil {
		fmt.Fprintf(&b, "    Session hit rate: %.1f%% (cached %d / prompt %d)\n",
			100**r.SessionHitRate, r.PairCachedTokens, r.PromptTokensTotal)
	} else if r.TotalInputContract == registry.ContractUnconfirmed {
		b.WriteString("    Token coverage: n/a (messages total_input unconfirmed; pass --messages-total-input exclusive|inclusive)\n")
	} else {
		b.WriteString("    Token coverage: n/a (no turns with hit + input fields observed)\n")
	}
	if r.WarmHitRate != nil {
		fmt.Fprintf(&b, "    Warm turns: %.1f%% token-weighted, %d/%d request-level\n",
			100**r.WarmHitRate, r.WarmHits, r.WarmObserved)
	} else {
		fmt.Fprintf(&b, "    Warm turns: %d/%d request-level (hit fields observed)\n", r.WarmHits, r.WarmObserved)
	}
	fmt.Fprintf(&b, "    Hit fields: observed %d, missing %d\n", r.HitObserved, r.HitMissing)
	if r.ColdTurnHit {
		b.WriteString("    Cold turn hit: yes (prefix may already be cached from a prior run)\n")
	} else {
		b.WriteString("    Cold turn hit: no\n")
	}
	if r.ColdTotal > 0 {
		fmt.Fprintf(&b, "    Cold %s vs warm p50 %s\n",
			r.ColdTotal.Round(time.Millisecond), r.WarmTotalP50.Round(time.Millisecond))
	}
	fmt.Fprintf(&b, "    Verdict: %s\n", r.Verdict)
	fmt.Fprintf(&b, "    Failed: %d/%d\n", r.FailedTurns, len(r.Turns))
	return b.String()
}
