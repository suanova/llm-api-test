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

type stubCacheCase struct {
	turns []registry.CacheTurn
}

func (s *stubCacheCase) ID() string   { return "stub:cache" }
func (s *stubCacheCase) Desc() string { return "stub" }
func (s *stubCacheCase) RunSession(context.Context, string, int, func(int)) []registry.CacheTurn {
	return s.turns
}

func turn(n, input, cached, written int, total time.Duration) registry.CacheTurn {
	return registry.CacheTurn{
		Turn: n, InputTokens: input, Cached: cached, CacheWrite: written,
		HitObserved: true, InputObserved: true, Total: total,
	}
}

func TestRunCacheAggregation(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 0, 5000, 1200*time.Millisecond),
		turn(2, 5030, 4970, 0, 340*time.Millisecond),
		turn(3, 5060, 5000, 0, 320*time.Millisecond),
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractInclusive, nil)
	if r.FailedTurns != 0 {
		t.Errorf("failed = %d, want 0", r.FailedTurns)
	}
	if r.SessionHitRate == nil || *r.SessionHitRate < 0.6597 || *r.SessionHitRate > 0.6617 {
		t.Errorf("session hit rate = %v, want ~0.6607 (9970/15090)", r.SessionHitRate)
	}
	if r.WarmHitRate == nil || *r.WarmHitRate < 0.9871 || *r.WarmHitRate > 0.9891 {
		t.Errorf("warm hit rate = %v, want ~0.9881 (9970/10090)", r.WarmHitRate)
	}
	if r.RequestLevelHit != 1.0 {
		t.Errorf("request-level hit = %v, want 1.0", r.RequestLevelHit)
	}
	if r.CachedTokensTotal != 9970 || r.InputTokensTotal != 15090 || r.PromptTokensTotal != 15090 || r.PairCachedTokens != 9970 {
		t.Errorf("totals = cached %d input %d prompt %d pairCached %d, want 9970/15090/15090/9970",
			r.CachedTokensTotal, r.InputTokensTotal, r.PromptTokensTotal, r.PairCachedTokens)
	}
	if r.TokenPairs != 3 || r.WarmTokenPairs != 2 {
		t.Errorf("pairs = %d/%d, want 3/2", r.TokenPairs, r.WarmTokenPairs)
	}
	if r.HitObserved != 3 || r.HitMissing != 0 || r.WarmObserved != 2 || r.ColdTurnHit {
		t.Errorf("observed/missing/warmObserved/coldHit = %d/%d/%d/%v, want 3/0/2/false",
			r.HitObserved, r.HitMissing, r.WarmObserved, r.ColdTurnHit)
	}
	if r.ColdTotal != 1200*time.Millisecond || r.WarmTotalP50 != 340*time.Millisecond {
		t.Errorf("cold/warm = %v/%v, want 1.2s/340ms (p50 of {340,320} by nearest-rank)", r.ColdTotal, r.WarmTotalP50)
	}
	if r.WarmTurns != 2 || r.WarmHits != 2 {
		t.Errorf("warm turns/hits = %d/%d, want 2/2", r.WarmTurns, r.WarmHits)
	}
	if r.Verdict != "cache observed" {
		t.Errorf("verdict = %q, want cache observed", r.Verdict)
	}
}

func TestRunCacheNoCacheObserved(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 0, 0, time.Second),
		turn(2, 5030, 0, 0, 900*time.Millisecond),
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractInclusive, nil)
	if r.Verdict != "no cache observed" {
		t.Errorf("verdict = %q, want no cache observed", r.Verdict)
	}
	if r.RequestLevelHit != 0 || r.WarmHitRate == nil || *r.WarmHitRate != 0 || r.SessionHitRate == nil || *r.SessionHitRate != 0 {
		t.Errorf("rates = %v/%v/%v, want 0/0/0", r.RequestLevelHit, r.WarmHitRate, r.SessionHitRate)
	}
}

func TestRunCacheInconclusiveOnFirstTurnFailure(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		{Turn: 1, Err: errors.New("boom")},
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractInclusive, nil)
	if r.Verdict != "inconclusive" {
		t.Errorf("verdict = %q, want inconclusive", r.Verdict)
	}
	if r.FailedTurns != 1 {
		t.Errorf("failed = %d, want 1", r.FailedTurns)
	}
}

func TestRunCacheObservedDespiteLateFailure(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 0, 5000, time.Second),
		turn(2, 5030, 4970, 0, 340*time.Millisecond),
		{Turn: 3, Err: errors.New("boom")},
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractInclusive, nil)
	if r.Verdict != "cache observed" {
		t.Errorf("verdict = %q, want cache observed", r.Verdict)
	}
	if r.FailedTurns != 1 || r.WarmTurns != 1 || r.WarmObserved != 1 {
		t.Errorf("failed/warm/observed = %d/%d/%d, want 1/1/1", r.FailedTurns, r.WarmTurns, r.WarmObserved)
	}
}

func TestRunCacheMissingHitFieldsInconclusive(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		{Turn: 1, InputTokens: 5000, InputObserved: true, Total: time.Second},
		{Turn: 2, InputTokens: 5030, InputObserved: true, Total: 900 * time.Millisecond},
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractInclusive, nil)
	if r.HitObserved != 0 || r.HitMissing != 2 || r.WarmObserved != 0 {
		t.Errorf("observed/missing = %d/%d warmObserved=%d, want 0/2/0", r.HitObserved, r.HitMissing, r.WarmObserved)
	}
	if r.SessionHitRate != nil || r.WarmHitRate != nil {
		t.Errorf("rates = %v/%v, want nil when no hit field observed", r.SessionHitRate, r.WarmHitRate)
	}
	if r.TokenPairs != 0 || r.WarmTokenPairs != 0 {
		t.Errorf("pairs = %d/%d, want 0/0", r.TokenPairs, r.WarmTokenPairs)
	}
	if r.Verdict != "inconclusive" {
		t.Errorf("verdict = %q, want inconclusive", r.Verdict)
	}
}

func TestRunCacheTotalInputContract(t *testing.T) {
	messagesTurns := []registry.CacheTurn{
		turn(1, 100, 0, 400, time.Second),
		turn(2, 50, 450, 0, 500*time.Millisecond),
	}
	cc := &stubCacheCase{turns: messagesTurns}

	r := RunCache(context.Background(), cc, "m", 2, registry.ContractUnconfirmed, nil)
	if r.SessionHitRate != nil || r.WarmHitRate != nil || r.TokenPairs != 0 || r.PromptTokensTotal != 0 {
		t.Errorf("unconfirmed: rates=%v/%v pairs=%d promptTotal=%d, want nil/nil/0/0",
			r.SessionHitRate, r.WarmHitRate, r.TokenPairs, r.PromptTokensTotal)
	}
	if r.InputTokensTotal != 150 || r.CachedTokensTotal != 450 {
		t.Errorf("unconfirmed raw totals = %d/%d, want 150/450", r.InputTokensTotal, r.CachedTokensTotal)
	}
	if r.Verdict != "cache observed" {
		t.Errorf("unconfirmed verdict = %q, want cache observed", r.Verdict)
	}

	r = RunCache(context.Background(), cc, "m", 2, registry.ContractExclusive, nil)
	// turn totals: 100+0+400=500 and 50+450+0=500; session=450/1000, warm=450/500.
	if r.TokenPairs != 2 || r.WarmTokenPairs != 1 || r.PromptTokensTotal != 1000 {
		t.Errorf("exclusive pairs/total = %d/%d/%d, want 2/1/1000", r.TokenPairs, r.WarmTokenPairs, r.PromptTokensTotal)
	}
	if r.SessionHitRate == nil || *r.SessionHitRate != 0.45 || r.WarmHitRate == nil || *r.WarmHitRate != 0.9 {
		t.Errorf("exclusive rates = %v/%v, want 0.45/0.9", r.SessionHitRate, r.WarmHitRate)
	}

	inclusive := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 500, 0, 0, time.Second),
		turn(2, 500, 450, 0, 500*time.Millisecond),
	}}
	r = RunCache(context.Background(), inclusive, "m", 2, registry.ContractInclusive, nil)
	if r.SessionHitRate == nil || *r.SessionHitRate != 0.45 || r.WarmHitRate == nil || *r.WarmHitRate != 0.9 {
		t.Errorf("inclusive rates = %v/%v, want 0.45/0.9", r.SessionHitRate, r.WarmHitRate)
	}
}

func TestRunCacheColdTurnHit(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 100, 0, time.Second),
		turn(2, 5030, 4970, 0, 500*time.Millisecond),
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractInclusive, nil)
	if !r.ColdTurnHit {
		t.Error("ColdTurnHit = false, want true when turn 1 reports cached tokens")
	}
}

func TestFormatCacheReport(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 0, 5000, 1200*time.Millisecond),
		turn(2, 5030, 4970, 0, 340*time.Millisecond),
		turn(3, 5060, 5000, 0, 320*time.Millisecond),
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractInclusive, nil)
	out := FormatCacheReport(r)
	for _, want := range []string{
		"stub:cache", "3 turns", "Turn", "read%",
		"Total input contract: inclusive",
		"Session hit rate: 66.1% (cached 9970 / prompt 15090)",
		"Warm turns: 98.8% token-weighted, 2/2 request-level",
		"Hit fields: observed 3, missing 0",
		"Cold turn hit: no",
		"Cold 1.2s vs warm p50 340ms", "Verdict: cache observed", "Failed: 0/3",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
}

func TestFormatCacheReportUnconfirmedMessages(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 100, 0, 400, time.Second),
		{Turn: 2, InputTokens: 50, Cached: 450, InputObserved: true, HitObserved: true, Total: 500 * time.Millisecond},
		{Turn: 3, InputTokens: 50, InputObserved: true, Total: 400 * time.Millisecond},
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractUnconfirmed, nil)
	out := FormatCacheReport(r)
	for _, want := range []string{
		"Total input contract: unconfirmed",
		"Token coverage: n/a (messages total_input unconfirmed; pass --messages-total-input exclusive|inclusive)",
		"Hit fields: observed 2, missing 1",
		"Turn  input  cached  written",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "read%") {
		t.Errorf("unconfirmed report must not show derived read%% column:\n%s", out)
	}
}

func TestCacheJSON(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 0, 5000, 1200*time.Millisecond),
		turn(2, 5030, 4970, 0, 340*time.Millisecond),
		{Turn: 3, Err: errors.New("boom")},
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractInclusive, nil)
	j := r.CacheJSON("m", "http://x", "chat")
	if j.Design != "session" || j.TotalInputContract != "inclusive" {
		t.Errorf("design/contract = %q/%q, want session/inclusive", j.Design, j.TotalInputContract)
	}
	if j.APIFormat != "chat" || j.Model != "m" || j.Verdict != "cache observed" {
		t.Errorf("metadata wrong: %+v", j)
	}
	if j.SessionHitRate == nil || *j.SessionHitRate <= 0 || j.WarmHitRate == nil || *j.WarmHitRate <= 0 {
		t.Errorf("rates wrong: %v/%v", j.SessionHitRate, j.WarmHitRate)
	}
	if j.ColdTotalMS != 1200 || j.WarmTotalP50MS != 340 {
		t.Errorf("cold/warm ms wrong: %+v", j)
	}
	if len(j.Turns) != 3 {
		t.Fatalf("got %d JSON turns, want 3", len(j.Turns))
	}
	t2 := j.Turns[1]
	if t2.Miss != 60 || t2.Cached != 4970 || t2.InputTokens != 5030 || t2.PromptTokens != 5030 || !t2.HitObserved || !t2.InputObserved {
		t.Errorf("turn 2 JSON = %+v, want prompt=5030 input=5030 miss=60 cached=4970 observed", t2)
	}
	if j.Turns[2].Error == "" || j.FailedTurns != 1 {
		t.Errorf("failed turn not surfaced: %+v", j)
	}
}

func TestCacheJSONUnconfirmedMessages(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 100, 0, 400, time.Second),
		{Turn: 2, InputTokens: 50, Cached: 450, HitObserved: true, InputObserved: true, Total: 500 * time.Millisecond},
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractUnconfirmed, nil)
	j := r.CacheJSON("m", "http://x", "messages")
	if j.SessionHitRate != nil || j.WarmHitRate != nil {
		t.Errorf("rates = %v/%v, want nil for unconfirmed", j.SessionHitRate, j.WarmHitRate)
	}
	if j.TotalInputContract != "unconfirmed" || j.PromptTokensTotal != 0 {
		t.Errorf("contract/total = %q/%d, want unconfirmed/0", j.TotalInputContract, j.PromptTokensTotal)
	}
	if j.InputTokensTotal != 150 || j.CachedTokensTotal != 450 {
		t.Errorf("raw totals = %d/%d, want 150/450", j.InputTokensTotal, j.CachedTokensTotal)
	}
	if j.Turns[1].PromptTokens != 0 || j.Turns[1].Miss != 0 {
		t.Errorf("turn 2 derived fields = %+v, want omitted/zero", j.Turns[1])
	}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{`"session_token_hit_rate"`, `"warm_token_hit_rate"`, `"prompt_tokens_total"`} {
		if strings.Contains(string(b), absent) {
			t.Errorf("unconfirmed JSON must omit %s: %s", absent, b)
		}
	}
}
