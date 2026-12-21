package runner

import (
	"encoding/json"
	"os"
	"time"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// The JSON report types below are the machine-readable output written by
// -o/--out (refactor_design.md, "JSON report"). Durations are integer
// milliseconds; rates are floats.

// StatsJSON is a duration/token summary in JSON form.
type StatsJSON struct {
	P50 int64 `json:"p50"`
	P90 int64 `json:"p90"`
	P95 int64 `json:"p95"`
	P99 int64 `json:"p99"`
	Min int64 `json:"min"`
	Max int64 `json:"max"`
}

// FloatStatsJSON is a float summary (TPS).
type FloatStatsJSON struct {
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

func statsJSON(s Summary) StatsJSON {
	ms := func(d time.Duration) int64 { return d.Milliseconds() }
	return StatsJSON{P50: ms(s.P50), P90: ms(s.P90), P95: ms(s.P95), P99: ms(s.P99), Min: ms(s.Min), Max: ms(s.Max)}
}

func floatStatsJSON(s FloatSummary) FloatStatsJSON {
	return FloatStatsJSON(s)
}

func intStatsJSON(s IntSummary) StatsJSON {
	return StatsJSON{P50: int64(s.P50), P90: int64(s.P90), P95: int64(s.P95), P99: int64(s.P99), Min: int64(s.Min), Max: int64(s.Max)}
}

// TokensJSON holds token-count summaries.
type TokensJSON struct {
	Completion StatsJSON `json:"completion"`
	Prompt     StatsJSON `json:"prompt"`
}

// CompatJSONReport is one (model, api_format) compatibility result.
type CompatJSONReport struct {
	Model     string             `json:"model"`
	BaseURL   string             `json:"base_url"`
	APIFormat string             `json:"api_format"`
	Stream    bool               `json:"stream"`
	Support   bool               `json:"support"` // true iff all cases pass
	Profile   *CompatJSONProfile `json:"profile,omitempty"`
	Cases     []CompatJSONCase   `json:"cases"`
}

// CompatJSONProfile is the baseline profile metadata attached to a report.
type CompatJSONProfile struct {
	Model     string `json:"model"`
	Source    string `json:"source"`
	Generated string `json:"generated"`
	Reviewed  string `json:"reviewed"`
}

// CompatJSONCase is one compatibility test result. Detail is the failure
// reason ("skipped: basic failed" for gated tests) and is omitted on pass.
type CompatJSONCase struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Intent   string              `json:"intent"`
	Verdict  string              `json:"verdict"`
	Support  bool                `json:"support"`
	Detail   string              `json:"detail,omitempty"`
	Evidence []registry.Exchange `json:"evidence,omitempty"`
}

// BuildCompatJSON converts compatibility results into a JSON report.
func BuildCompatJSON(model, baseURL, apiFormat string, stream bool, results []CaseResult) CompatJSONReport {
	rep := CompatJSONReport{
		Model:     model,
		BaseURL:   baseURL,
		APIFormat: apiFormat,
		Stream:    stream,
		Support:   !AnyFailed(results),
		Cases:     make([]CompatJSONCase, 0, len(results)),
	}
	for _, r := range results {
		c := CompatJSONCase{
			ID:       r.Case.ID(),
			Name:     r.Case.Name(),
			Intent:   string(r.Case.Intent()),
			Verdict:  string(r.Result.Verdict),
			Support:  r.Result.Pass(),
			Evidence: r.Result.Exchanges,
		}
		if !r.Result.Pass() {
			c.Detail = r.Result.Detail
		}
		rep.Cases = append(rep.Cases, c)
	}
	return rep
}

// ValidJSON counts timing observations that were recorded (non-zero) out of
// total_requests; missing = total_requests - count.
type ValidJSON struct {
	TTFB  int `json:"ttfb,omitempty"`
	TTFT  int `json:"ttft,omitempty"`
	Total int `json:"total"`
}

// SlowJSON counts valid TTFT observations over fixed thresholds. The
// denominators are valid.ttft (observed) and total_requests (attempts).
type SlowJSON struct {
	GT5s  int `json:"gt_5s"`
	GT10s int `json:"gt_10s"`
	GT20s int `json:"gt_20s"`
}

// AssertionJSON reports scenario answer-check results.
type AssertionJSON struct {
	Checked int `json:"checked"`
	Passed  int `json:"passed"`
}

// ConnJSON is the connection-level observability record for one request
// (httptrace GotConn events). Attempts > 1 means net/http retried on another
// connection, e.g. after a silently stale idle connection.
type ConnJSON struct {
	Attempts int   `json:"attempts,omitempty"`
	Reused   int   `json:"reused,omitempty"`
	New      int   `json:"new,omitempty"`
	WasIdle  bool  `json:"was_idle,omitempty"`
	IdleMS   int64 `json:"idle_ms,omitempty"`
	Retried  bool  `json:"retried,omitempty"`
}

func connJSON(s httpx.ConnSnapshot) *ConnJSON {
	if s.Attempts == 0 {
		return nil
	}
	return &ConnJSON{
		Attempts: s.Attempts,
		Reused:   s.Reused,
		New:      s.New,
		WasIdle:  s.WasIdle,
		IdleMS:   s.IdleMS,
		Retried:  s.Retried,
	}
}

// RequestJSON is one benchmark request in JSON form, kept per request so the
// vendor benchmark's per-request statistics can be recomputed. TPOTMS is the
// decode time per output token, (total - ttft) / completion_tokens, matching
// the vendor's TPOT definition; OTPS is its reciprocal.
type RequestJSON struct {
	TTFBMS           int64     `json:"ttfb_ms,omitempty"`
	TTFTMS           int64     `json:"ttft_ms,omitempty"`
	TotalMS          int64     `json:"total_ms"`
	TPOTMS           float64   `json:"tpot_ms,omitempty"`
	OTPS             float64   `json:"otps,omitempty"`
	PromptTokens     int       `json:"prompt_tokens,omitempty"`
	CompletionTokens int       `json:"completion_tokens,omitempty"`
	CachedTokens     int       `json:"cached_tokens,omitempty"`
	ReasoningTokens  int       `json:"reasoning_tokens,omitempty"`
	Chunks           int       `json:"chunks,omitempty"`
	Error            string    `json:"error,omitempty"`
	StartedAt        string    `json:"started_at,omitempty"`
	AnswerOK         *bool     `json:"answer_ok,omitempty"`
	Conn             *ConnJSON `json:"conn,omitempty"`
}

// requestJSON converts one per-request observation. Failed requests carry
// their error and no derived rates.
func requestJSON(m registry.Metrics) RequestJSON {
	j := RequestJSON{
		TTFBMS:           m.TTFB.Milliseconds(),
		TTFTMS:           m.TTFT.Milliseconds(),
		TotalMS:          m.Total.Milliseconds(),
		PromptTokens:     m.PromptTokens,
		CompletionTokens: m.CompletionTokens,
		CachedTokens:     m.CachedTokens,
		ReasoningTokens:  m.ReasoningTokens,
		Chunks:           m.Chunks,
	}
	if !m.Started.IsZero() {
		j.StartedAt = m.Started.UTC().Format(time.RFC3339Nano)
	}
	j.Conn = connJSON(m.Conn)
	if m.Asserted {
		ok := m.AssertOK
		j.AnswerOK = &ok
	}
	if m.Err != nil {
		j.Error = m.Err.Error()
		return j
	}
	if decode := m.Total - m.TTFT; decode > 0 && m.CompletionTokens > 0 {
		j.TPOTMS = float64(decode) / float64(time.Millisecond) / float64(m.CompletionTokens)
		j.OTPS = float64(m.CompletionTokens) / decode.Seconds()
	}
	return j
}

// BenchmarkJSONReport is one benchmark run.
type BenchmarkJSONReport struct {
	Model             string          `json:"model"`
	BaseURL           string          `json:"base_url"`
	APIFormat         string          `json:"api_format"`
	CaseID            string          `json:"case_id"`
	Mode              string          `json:"mode"`   // latency | throughput
	Prompt            string          `json:"prompt"` // pong | long | filler
	Scenario          string          `json:"scenario,omitempty"`
	FreshConnection   bool            `json:"fresh_connection,omitempty"`
	Stream            bool            `json:"stream"`
	Iterations        int             `json:"iterations"`
	Concurrency       int             `json:"concurrency"`
	TotalRequests     int             `json:"total_requests"` // iterations * concurrency
	Failed            int             `json:"failed"`
	Errors            []string        `json:"errors,omitempty"` // per-request error text of failed requests
	ConnTurns         int             `json:"conn_turns,omitempty"`
	ConnReused        int             `json:"conn_reused,omitempty"`
	ConnNew           int             `json:"conn_new,omitempty"`
	ConnRetried       int             `json:"conn_retried,omitempty"`
	TTFB              *StatsJSON      `json:"ttfb,omitempty"` // omitted when !stream
	TTFT              *StatsJSON      `json:"ttft,omitempty"`
	Total             StatsJSON       `json:"total"`
	TPOT              *StatsJSON      `json:"tpot,omitempty"` // throughput mode, streamed
	TPS               *FloatStatsJSON `json:"tps,omitempty"`
	Tokens            *TokensJSON     `json:"tokens,omitempty"`
	InputTokens       int             `json:"input_tokens,omitempty"`
	InputTokensPerSec float64         `json:"input_tokens_per_sec,omitempty"`
	CachedTokens      int             `json:"cached_tokens,omitempty"`
	CacheHitRate      float64         `json:"cache_hit_rate,omitempty"`
	AvgContentBytes   int64           `json:"avg_content_bytes,omitempty"`
	AvgChunks         int64           `json:"avg_chunks,omitempty"`
	RPS               float64         `json:"rps"`
	TokensPerSec      float64         `json:"tokens_per_sec,omitempty"`
	ElapsedMS         int64           `json:"elapsed_ms"`
	StartedAt         string          `json:"started_at,omitempty"`
	FinishedAt        string          `json:"finished_at,omitempty"`
	Valid             *ValidJSON      `json:"valid,omitempty"`
	Slow              *SlowJSON       `json:"slow,omitempty"`
	Assertion         *AssertionJSON  `json:"assertion,omitempty"`
	Requests          []RequestJSON   `json:"requests,omitempty"`
	// Rate mode (--rps) offering stats; omitted for wave-based runs.
	OfferedRPS  float64    `json:"offered_rps,omitempty"`
	DurationMS  int64      `json:"duration_ms,omitempty"`
	Sent        int        `json:"sent,omitempty"`
	Shed        int        `json:"shed,omitempty"`
	HTTP429     int        `json:"http_429,omitempty"`
	HTTP5xx     int        `json:"http_5xx,omitempty"`
	Incomplete  int        `json:"incomplete,omitempty"`
	AchievedRPS float64    `json:"achieved_rps,omitempty"`
	InFlight    *StatsJSON `json:"in_flight,omitempty"`
}

// JSON converts a benchmark report into machine-readable form. Stream-only
// and throughput-only indicators are omitted when not meaningful.
func (r BenchmarkReport) JSON(model, baseURL, apiFormat string) BenchmarkJSONReport {
	j := BenchmarkJSONReport{
		Model:             model,
		BaseURL:           baseURL,
		APIFormat:         apiFormat,
		CaseID:            r.CaseID,
		Mode:              r.Mode,
		Prompt:            r.Prompt,
		Scenario:          r.Scenario,
		FreshConnection:   r.FreshConnection,
		Stream:            r.Stream,
		Iterations:        r.Iterations,
		Concurrency:       r.Concurrency,
		TotalRequests:     r.TotalRequests,
		Failed:            r.Failed,
		Errors:            r.Errors,
		ConnTurns:         r.ConnTurns,
		ConnReused:        r.ConnReused,
		ConnNew:           r.ConnNew,
		ConnRetried:       r.ConnRetried,
		Total:             statsJSON(r.Total),
		InputTokens:       r.InputTokens,
		InputTokensPerSec: r.InputTokensPerSec,
		CachedTokens:      r.CachedTokens,
		CacheHitRate:      r.CacheHitRate,
		AvgContentBytes:   r.AvgContentBytes,
		AvgChunks:         r.AvgChunks,
		RPS:               r.RPS,
		TokensPerSec:      r.TokensPerSec,
		ElapsedMS:         r.Elapsed.Milliseconds(),
	}
	for _, m := range r.Samples {
		j.Requests = append(j.Requests, requestJSON(m))
	}
	if r.OfferedRPS > 0 {
		j.OfferedRPS = r.OfferedRPS
		j.DurationMS = r.Duration.Milliseconds()
		j.Sent = r.Sent
		j.Shed = r.Shed
		j.HTTP429 = r.HTTP429
		j.HTTP5xx = r.HTTP5xx
		j.Incomplete = r.Incomplete
		j.AchievedRPS = r.AchievedRPS
		inf := intStatsJSON(r.InFlight)
		j.InFlight = &inf
	}
	if r.Stream {
		ttfb := statsJSON(r.TTFB)
		ttft := statsJSON(r.TTFT)
		j.TTFB = &ttfb
		j.TTFT = &ttft
	}
	if r.Mode == "throughput" && r.Stream {
		tpot := statsJSON(r.TPOT)
		tps := floatStatsJSON(r.TPS)
		tokens := TokensJSON{
			Completion: intStatsJSON(r.Tokens.Completion),
			Prompt:     intStatsJSON(r.Tokens.Prompt),
		}
		j.TPOT = &tpot
		j.TPS = &tps
		j.Tokens = &tokens
	}
	if !r.Started.IsZero() {
		j.StartedAt = r.Started.UTC().Format(time.RFC3339Nano)
	}
	if !r.Finished.IsZero() {
		j.FinishedAt = r.Finished.UTC().Format(time.RFC3339Nano)
	}
	valid := ValidJSON{TTFB: r.ValidTTFB, TTFT: r.ValidTTFT, Total: r.ValidTotal}
	if !r.Stream {
		valid.TTFB, valid.TTFT = 0, 0
	}
	j.Valid = &valid
	if r.Stream {
		j.Slow = &SlowJSON{GT5s: r.SlowTTFT5s, GT10s: r.SlowTTFT10s, GT20s: r.SlowTTFT20s}
	}
	if r.AssertionChecked > 0 {
		j.Assertion = &AssertionJSON{Checked: r.AssertionChecked, Passed: r.AssertionPassed}
	}
	return j
}

// CacheJSONTurn is one session turn in JSON form.
type CacheJSONTurn struct {
	Turn          int    `json:"turn"`
	InputTokens   int    `json:"input_tokens"`
	InputObserved bool   `json:"input_observed"`
	PromptTokens  int    `json:"prompt_tokens,omitempty"`
	Cached        int    `json:"cached"`
	CacheWrite    int    `json:"cache_write"`
	HitObserved   bool   `json:"hit_observed"`
	Miss          int    `json:"miss,omitempty"`
	TotalMS       int64  `json:"total_ms"`
	Error         string `json:"error,omitempty"`
}

// CacheJSONReport is one cache session.
type CacheJSONReport struct {
	Model              string          `json:"model"`
	BaseURL            string          `json:"base_url"`
	APIFormat          string          `json:"api_format"`
	CaseID             string          `json:"case_id"`
	Design             string          `json:"design"`
	TotalInputContract string          `json:"total_input_contract"`
	Turns              []CacheJSONTurn `json:"turns"`
	SessionHitRate     *float64        `json:"session_token_hit_rate,omitempty"`
	WarmHitRate        *float64        `json:"warm_token_hit_rate,omitempty"`
	RequestLevelHit    float64         `json:"warm_request_hit_rate"`
	HitObserved        int             `json:"hit_observed"`
	HitMissing         int             `json:"hit_missing"`
	WarmObserved       int             `json:"warm_observed"`
	ColdTurnHit        bool            `json:"cold_turn_hit"`
	TokenPairs         int             `json:"token_pairs"`
	WarmTokenPairs     int             `json:"warm_token_pairs"`
	InputTokensTotal   int64           `json:"input_tokens_total"`
	CachedTokensTotal  int64           `json:"cached_tokens_total"`
	PromptTokensTotal  int64           `json:"prompt_tokens_total,omitempty"`
	ColdTotalMS        int64           `json:"cold_total_ms"`
	WarmTotalP50MS     int64           `json:"warm_total_p50_ms"`
	FailedTurns        int             `json:"failed_turns"`
	Verdict            string          `json:"verdict"`
}

// CacheJSON converts a cache report into machine-readable form.
func (r CacheReport) CacheJSON(model, baseURL, apiFormat string) CacheJSONReport {
	j := CacheJSONReport{
		Model:              model,
		BaseURL:            baseURL,
		APIFormat:          apiFormat,
		CaseID:             r.CaseID,
		Design:             "session",
		TotalInputContract: string(r.TotalInputContract),
		SessionHitRate:     r.SessionHitRate,
		WarmHitRate:        r.WarmHitRate,
		RequestLevelHit:    r.RequestLevelHit,
		HitObserved:        r.HitObserved,
		HitMissing:         r.HitMissing,
		WarmObserved:       r.WarmObserved,
		ColdTurnHit:        r.ColdTurnHit,
		TokenPairs:         r.TokenPairs,
		WarmTokenPairs:     r.WarmTokenPairs,
		InputTokensTotal:   r.InputTokensTotal,
		CachedTokensTotal:  r.CachedTokensTotal,
		PromptTokensTotal:  r.PromptTokensTotal,
		ColdTotalMS:        r.ColdTotal.Milliseconds(),
		WarmTotalP50MS:     r.WarmTotalP50.Milliseconds(),
		FailedTurns:        r.FailedTurns,
		Verdict:            r.Verdict,
		Turns:              make([]CacheJSONTurn, 0, len(r.Turns)),
	}
	for _, t := range r.Turns {
		jt := CacheJSONTurn{
			Turn:          t.Turn,
			InputTokens:   t.InputTokens,
			InputObserved: t.InputObserved,
			Cached:        t.Cached,
			CacheWrite:    t.CacheWrite,
			HitObserved:   t.HitObserved,
			TotalMS:       t.Total.Milliseconds(),
		}
		if total, known := cacheTurnTotal(t, r.TotalInputContract); known {
			jt.PromptTokens = total
			if t.HitObserved {
				jt.Miss = total - t.Cached - t.CacheWrite
			}
		}
		if t.Err != nil {
			jt.Error = t.Err.Error()
		}
		j.Turns = append(j.Turns, jt)
	}
	return j
}

// CachePhaseJSONReport is one phase of a groups-design cache report.
type CachePhaseJSONReport struct {
	Phase              string     `json:"phase"`
	Requests           int        `json:"requests"`
	HitFieldObserved   int        `json:"hit_field_observed"`
	HitFieldMissing    int        `json:"hit_field_missing"`
	HitRequests        int        `json:"hit_requests"`
	RequestHitRate     float64    `json:"request_hit_rate"`
	TokenCoverage      *float64   `json:"token_coverage,omitempty"`
	TokenCoveragePairs int        `json:"token_coverage_pairs"`
	AssertPassed       int        `json:"assert_passed"`
	Valid              *ValidJSON `json:"valid"`
	TTFB               *StatsJSON `json:"ttfb,omitempty"`
	TTFT               *StatsJSON `json:"ttft,omitempty"`
	Total              StatsJSON  `json:"total"`
}

// CacheProbeJSON is one groups-design probe in JSON form.
type CacheProbeJSON struct {
	Group         int    `json:"group"`
	Phase         string `json:"phase"`
	Branch        string `json:"branch"`
	InputTokens   int    `json:"input_tokens"`
	Cached        int    `json:"cached"`
	CacheWrite    int    `json:"cache_write"`
	HitObserved   bool   `json:"hit_observed"`
	InputObserved bool   `json:"input_observed"`
	AssertOK      bool   `json:"assert_ok"`
	TTFBMS        int64  `json:"ttfb_ms,omitempty"`
	TTFTMS        int64  `json:"ttft_ms,omitempty"`
	TotalMS       int64  `json:"total_ms"`
	Error         string `json:"error,omitempty"`
}

// CacheGroupsJSONReport is one groups-design cache run.
type CacheGroupsJSONReport struct {
	Model               string                 `json:"model"`
	BaseURL             string                 `json:"base_url"`
	APIFormat           string                 `json:"api_format"`
	CaseID              string                 `json:"case_id"`
	Design              string                 `json:"design"`
	Groups              int                    `json:"groups"`
	TotalInputContract  string                 `json:"total_input_contract"`
	Phases              []CachePhaseJSONReport `json:"phases"`
	Probes              []CacheProbeJSON       `json:"probes"`
	IndependentGroups   int                    `json:"independent_groups"`
	PairedGroups        int                    `json:"paired_groups"`
	WarmMinusColdTTFTMS *int64                 `json:"warm_minus_cold_ttft_ms,omitempty"`
	ColdPollution       int                    `json:"cold_pollution"`
	Assertion           *AssertionJSON         `json:"assertion,omitempty"`
	Failed              int                    `json:"failed"`
	Verdict             string                 `json:"verdict"`
	ElapsedMS           int64                  `json:"elapsed_ms"`
}

// CacheGroupsJSON converts a groups report into machine-readable form.
func (r CacheGroupsReport) CacheGroupsJSON(model, baseURL, apiFormat string) CacheGroupsJSONReport {
	j := CacheGroupsJSONReport{
		Model:              model,
		BaseURL:            baseURL,
		APIFormat:          apiFormat,
		CaseID:             r.CaseID,
		Design:             "groups",
		Groups:             r.Groups,
		TotalInputContract: string(r.TotalInputContract),
		IndependentGroups:  r.IndependentGroups,
		PairedGroups:       r.PairedGroups,
		ColdPollution:      r.ColdPollution,
		Failed:             r.Failed,
		Verdict:            r.Verdict,
		ElapsedMS:          r.Elapsed.Milliseconds(),
		Phases:             make([]CachePhaseJSONReport, 0, len(r.Phases)),
		Probes:             make([]CacheProbeJSON, 0, len(r.Probes)),
	}
	if r.WarmMinusColdTTFT != nil {
		ms := r.WarmMinusColdTTFT.Milliseconds()
		j.WarmMinusColdTTFTMS = &ms
	}
	if r.AssertionChecked > 0 {
		j.Assertion = &AssertionJSON{Checked: r.AssertionChecked, Passed: r.AssertionPassed}
	}
	for _, ph := range r.Phases {
		ttfb := statsJSON(ph.TTFB)
		ttft := statsJSON(ph.TTFT)
		j.Phases = append(j.Phases, CachePhaseJSONReport{
			Phase:              ph.Phase,
			Requests:           ph.Requests,
			HitFieldObserved:   ph.HitObserved,
			HitFieldMissing:    ph.HitMissing,
			HitRequests:        ph.HitRequests,
			RequestHitRate:     ph.RequestHitRate,
			TokenCoverage:      ph.TokenCoverage,
			TokenCoveragePairs: ph.TokenCoveragePairs,
			AssertPassed:       ph.AssertPassed,
			Valid:              &ValidJSON{TTFB: ph.ValidTTFB, TTFT: ph.ValidTTFT, Total: ph.ValidTotal},
			TTFB:               &ttfb,
			TTFT:               &ttft,
			Total:              statsJSON(ph.Total),
		})
	}
	for _, p := range r.Probes {
		jp := CacheProbeJSON{
			Group:         p.Group,
			Phase:         p.Phase,
			Branch:        p.Branch,
			InputTokens:   p.InputTokens,
			Cached:        p.Cached,
			CacheWrite:    p.CacheWrite,
			HitObserved:   p.HitObserved,
			InputObserved: p.InputObserved,
			AssertOK:      p.AssertOK,
			TTFBMS:        p.TTFB.Milliseconds(),
			TTFTMS:        p.TTFT.Milliseconds(),
			TotalMS:       p.Total.Milliseconds(),
		}
		if p.Err != nil {
			jp.Error = p.Err.Error()
		}
		j.Probes = append(j.Probes, jp)
	}
	return j
}

// WriteJSON writes v as indented JSON to path.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// SoakJSONClassCount is one failure-class tally in JSON form.
type SoakJSONClassCount struct {
	Class string `json:"class"`
	Count int    `json:"count"`
}

// SoakJSONFailure is one failed soak turn in JSON form.
type SoakJSONFailure struct {
	ElapsedMS int64     `json:"elapsed_ms"`
	Turn      int       `json:"turn"`
	Long      bool      `json:"long,omitempty"`
	Class     string    `json:"class"`
	TotalMS   int64     `json:"total_ms"`
	Detail    string    `json:"detail,omitempty"`
	Conn      *ConnJSON `json:"conn,omitempty"`
}

// SoakJSONProbe is one idle-probe outcome in JSON form.
type SoakJSONProbe struct {
	AtMS    int64     `json:"at_ms"`
	GapMS   int64     `json:"gap_ms"`
	Turn    int       `json:"turn"`
	Class   string    `json:"class"`
	TotalMS int64     `json:"total_ms"`
	Conn    *ConnJSON `json:"conn,omitempty"`
}

// SoakJSONBucket is one latency bucket in JSON form. P50MS is the p50 of
// ok-turn totals and is omitted when the bucket has no ok turns.
type SoakJSONBucket struct {
	StartMS int64 `json:"start_ms"`
	Turns   int   `json:"turns"`
	Ok      int   `json:"ok"`
	P50MS   int64 `json:"p50_ms,omitempty"`
}

// SoakJSONReport is one soak session in JSON form.
type SoakJSONReport struct {
	Model       string               `json:"model"`
	BaseURL     string               `json:"base_url"`
	APIFormat   string               `json:"api_format"`
	CaseID      string               `json:"case_id"`
	DurationMS  int64                `json:"duration_ms"`
	IntervalMS  int64                `json:"interval_ms"`
	StallMS     int64                `json:"stall_ms"`
	LongEvery   int                  `json:"long_every"`
	Turns       int                  `json:"turns"`
	Ok          int                  `json:"ok_turns"`
	Failed      int                  `json:"failed_turns"`
	LongTurns   int                  `json:"long_turns"`
	Aborted     bool                 `json:"aborted"`
	ConnTurns   int                  `json:"conn_turns,omitempty"`
	ConnReused  int                  `json:"conn_reused,omitempty"`
	ConnNew     int                  `json:"conn_new,omitempty"`
	ConnRetried int                  `json:"conn_retried,omitempty"`
	Classes     []SoakJSONClassCount `json:"classes"`
	Failures    []SoakJSONFailure    `json:"failures,omitempty"`
	Probes      []SoakJSONProbe      `json:"idle_probes,omitempty"`
	Buckets     []SoakJSONBucket     `json:"latency_buckets"`
	OkP50MS     int64                `json:"ok_total_p50_ms,omitempty"`
	ElapsedMS   int64                `json:"elapsed_ms"`
}

// SoakJSON converts a soak report into machine-readable form.
func (r SoakReport) SoakJSON(model, baseURL, apiFormat string) SoakJSONReport {
	j := SoakJSONReport{
		Model:       model,
		BaseURL:     baseURL,
		APIFormat:   apiFormat,
		CaseID:      r.CaseID,
		DurationMS:  r.Planned.Milliseconds(),
		IntervalMS:  r.Interval.Milliseconds(),
		StallMS:     r.Stall.Milliseconds(),
		LongEvery:   r.LongEvery,
		Turns:       r.Turns,
		Ok:          r.Ok,
		Failed:      r.Failed,
		LongTurns:   r.LongTurns,
		Aborted:     r.Aborted,
		ConnTurns:   r.ConnTurns,
		ConnReused:  r.ConnReused,
		ConnNew:     r.ConnNew,
		ConnRetried: r.ConnRetried,
		OkP50MS:     r.OkTotalP50.Milliseconds(),
		ElapsedMS:   r.Elapsed.Milliseconds(),
		Classes:     make([]SoakJSONClassCount, 0, len(r.ClassCounts)),
		Failures:    make([]SoakJSONFailure, 0, len(r.Failures)),
		Probes:      make([]SoakJSONProbe, 0, len(r.Probes)),
		Buckets:     make([]SoakJSONBucket, 0, len(r.Buckets)),
	}
	for _, c := range r.ClassCounts {
		j.Classes = append(j.Classes, SoakJSONClassCount{Class: string(c.Class), Count: c.Count})
	}
	for _, f := range r.Failures {
		jf := SoakJSONFailure{
			ElapsedMS: f.Elapsed.Milliseconds(),
			Turn:      f.Turn,
			Long:      f.Long,
			Class:     string(f.Class),
			TotalMS:   f.Total.Milliseconds(),
			Conn:      connJSON(f.Conn),
		}
		if f.Err != nil {
			jf.Detail = f.Err.Error()
		}
		j.Failures = append(j.Failures, jf)
	}
	for _, p := range r.Probes {
		j.Probes = append(j.Probes, SoakJSONProbe{
			AtMS:    p.At.Milliseconds(),
			GapMS:   p.Gap.Milliseconds(),
			Turn:    p.Turn,
			Class:   string(p.Class),
			TotalMS: p.Total.Milliseconds(),
			Conn:    connJSON(p.Conn),
		})
	}
	for _, b := range r.Buckets {
		j.Buckets = append(j.Buckets, SoakJSONBucket{
			StartMS: b.Start.Milliseconds(),
			Turns:   b.Turns,
			Ok:      b.Ok,
			P50MS:   b.TotalP50.Milliseconds(),
		})
	}
	return j
}

// GatePhaseJSON is one phase (warmup or steady) of a TTFT gate tier run.
type GatePhaseJSON struct {
	Sent       int   `json:"sent"`
	Shed       int   `json:"shed"`
	Completed  int   `json:"completed"`
	Incomplete int   `json:"incomplete"`
	Failed     int   `json:"failed"`
	HTTP429    int   `json:"http_429"`
	HTTP5xx    int   `json:"http_5xx"`
	ElapsedMS  int64 `json:"elapsed_ms"`
}

// GateCacheJSON is the cache-hit-stability result of one tier.
type GateCacheJSON struct {
	Status             string   `json:"status"`
	HitFieldObserved   int      `json:"hit_field_observed"`
	HitFieldMissing    int      `json:"hit_field_missing"`
	CachedTokensTotal  int64    `json:"cached_tokens_total"`
	CoveragePairs      int      `json:"coverage_pairs"`
	TokenCoverage      *float64 `json:"token_coverage,omitempty"`
	FirstHalfCoverage  *float64 `json:"first_half_coverage,omitempty"`
	SecondHalfCoverage *float64 `json:"second_half_coverage,omitempty"`
	HalfDelta          *float64 `json:"half_delta,omitempty"`
}

// GateThresholdsJSON compares TTFT percentiles with the A.5.1 standard
// minimum thresholds for the tier.
type GateThresholdsJSON struct {
	P50LimitMS int64 `json:"p50_limit_ms"`
	P90LimitMS int64 `json:"p90_limit_ms"`
	P99LimitMS int64 `json:"p99_limit_ms,omitempty"`
	P50OK      bool  `json:"p50_ok"`
	P90OK      bool  `json:"p90_ok"`
	P99OK      *bool `json:"p99_ok,omitempty"`
	P99Judged  bool  `json:"p99_judged"`
}

// GateJSONReport is one TTFT gate tier run in JSON form.
type GateJSONReport struct {
	Model              string             `json:"model"`
	BaseURL            string             `json:"base_url"`
	APIFormat          string             `json:"api_format"`
	CaseID             string             `json:"case_id"`
	Scenario           string             `json:"scenario"`
	Tier               string             `json:"tier"`
	Applicable         bool               `json:"applicable"`
	SampleInputTokens  int                `json:"sample_input_tokens,omitempty"`
	TargetRPM          int                `json:"target_rpm,omitempty"`
	MaxInFlight        int                `json:"max_in_flight,omitempty"`
	RequestTimeoutMS   int64              `json:"request_timeout_ms,omitempty"`
	WarmupMS           int64              `json:"warmup_ms,omitempty"`
	SteadyCapMS        int64              `json:"steady_cap_ms,omitempty"`
	MinValid           int                `json:"min_valid,omitempty"`
	JudgeP99           bool               `json:"judge_p99,omitempty"`
	Warmup             GatePhaseJSON      `json:"warmup"`
	Steady             GatePhaseJSON      `json:"steady"`
	Valid              int                `json:"valid"`
	OutOfTier          int                `json:"out_of_tier"`
	TTFT               *StatsJSON         `json:"ttft,omitempty"`
	CompletionTokens   *StatsJSON         `json:"completion_tokens,omitempty"`
	CompletionObserved int                `json:"completion_observed"`
	CompletionMissing  int                `json:"completion_missing,omitempty"`
	Cache              GateCacheJSON      `json:"cache"`
	Thresholds         GateThresholdsJSON `json:"thresholds"`
	Status             string             `json:"status"`
	Reasons            []string           `json:"reasons,omitempty"`
}

func gatePhaseJSON(s GatePhaseStats) GatePhaseJSON {
	return GatePhaseJSON{
		Sent:       s.Sent,
		Shed:       s.Shed,
		Completed:  s.Completed,
		Incomplete: s.Incomplete,
		Failed:     s.Failed,
		HTTP429:    s.HTTP429,
		HTTP5xx:    s.HTTP5xx,
		ElapsedMS:  s.Elapsed.Milliseconds(),
	}
}

// GateJSON converts one tier report into machine-readable form.
func (r GateTierReport) GateJSON(model, baseURL, apiFormat string) GateJSONReport {
	j := GateJSONReport{
		Model:              model,
		BaseURL:            baseURL,
		APIFormat:          apiFormat,
		CaseID:             r.CaseID,
		Scenario:           "gate",
		Tier:               r.Tier.Name,
		Applicable:         r.Plan.Applicable,
		SampleInputTokens:  r.Plan.SampleInput,
		TargetRPM:          r.Plan.RPM,
		MaxInFlight:        r.Plan.MaxInFlight,
		RequestTimeoutMS:   r.Plan.RequestTimeout.Milliseconds(),
		WarmupMS:           r.Plan.Warmup.Milliseconds(),
		SteadyCapMS:        r.Plan.SteadyCap.Milliseconds(),
		MinValid:           r.Plan.MinValid,
		JudgeP99:           r.Plan.JudgeP99,
		Warmup:             gatePhaseJSON(r.Warmup),
		Steady:             gatePhaseJSON(r.Steady),
		Valid:              r.Valid,
		OutOfTier:          r.OutOfTier,
		CompletionObserved: r.CompletionObserved,
		CompletionMissing:  r.CompletionMissing,
		Cache: GateCacheJSON{
			Status:             r.Cache.Status,
			HitFieldObserved:   r.Cache.HitFieldObserved,
			HitFieldMissing:    r.Cache.HitFieldMissing,
			CachedTokensTotal:  r.Cache.CachedTokensTotal,
			CoveragePairs:      r.Cache.CoveragePairs,
			TokenCoverage:      r.Cache.CoverageMedian,
			FirstHalfCoverage:  r.Cache.FirstHalfCoverage,
			SecondHalfCoverage: r.Cache.SecondHalfCoverage,
			HalfDelta:          r.Cache.HalfDelta,
		},
		Thresholds: GateThresholdsJSON{
			P50LimitMS: r.Tier.P50Limit.Milliseconds(),
			P90LimitMS: r.Tier.P90Limit.Milliseconds(),
			P99LimitMS: r.Tier.P99Limit.Milliseconds(),
			P50OK:      r.P50OK,
			P90OK:      r.P90OK,
			P99OK:      r.P99OK,
			P99Judged:  r.P99OK != nil,
		},
		Status:  string(r.Status),
		Reasons: r.Reasons,
	}
	if r.Status != GateNotApplicable {
		ttft := statsJSON(r.TTFT)
		completion := intStatsJSON(r.CompletionTokens)
		j.TTFT = &ttft
		j.CompletionTokens = &completion
	}
	return j
}

// SanityDomainJSON counts passes for one quality-sanity domain.
type SanityDomainJSON struct {
	Domain string `json:"domain"`
	Passed int    `json:"passed"`
	Total  int    `json:"total"`
}

// SanityJSONCase is one quality-sanity question result with its evidence.
type SanityJSONCase struct {
	ID       string              `json:"id"`
	Domain   string              `json:"domain"`
	Prompt   string              `json:"prompt"`
	Expected string              `json:"expected"`
	Grade    string              `json:"grade"`
	Verdict  string              `json:"verdict"`
	Actual   string              `json:"actual,omitempty"`
	Detail   string              `json:"detail,omitempty"`
	Evidence []registry.Exchange `json:"evidence,omitempty"`
}

// SanityJSONReport is one (model, api_format) quality-sanity report.
type SanityJSONReport struct {
	Model     string             `json:"model"`
	BaseURL   string             `json:"base_url"`
	APIFormat string             `json:"api_format"`
	Suite     string             `json:"suite"`
	Support   bool               `json:"support"` // true iff all questions pass
	Passed    int                `json:"passed"`
	Total     int                `json:"total"`
	Domains   []SanityDomainJSON `json:"domains"`
	Cases     []SanityJSONCase   `json:"cases"`
}

// BuildSanityJSON converts quality-sanity results into a JSON report.
func BuildSanityJSON(model, baseURL, apiFormat string, results []SanityCaseResult) SanityJSONReport {
	rep := SanityJSONReport{
		Model:     model,
		BaseURL:   baseURL,
		APIFormat: apiFormat,
		Suite:     SanitySuite,
		Total:     len(results),
		Domains:   make([]SanityDomainJSON, 0, 6),
		Cases:     make([]SanityJSONCase, 0, len(results)),
	}
	domainIdx := map[string]int{}
	for _, r := range results {
		i, ok := domainIdx[r.Question.Domain]
		if !ok {
			i = len(rep.Domains)
			domainIdx[r.Question.Domain] = i
			rep.Domains = append(rep.Domains, SanityDomainJSON{Domain: r.Question.Domain})
		}
		rep.Domains[i].Total++
		c := SanityJSONCase{
			ID:       r.Question.ID,
			Domain:   r.Question.Domain,
			Prompt:   r.Question.Prompt,
			Expected: r.Question.Expected,
			Grade:    string(r.Question.Grade),
			Verdict:  r.Verdict,
			Actual:   r.Actual,
		}
		if r.Verdict == "PASS" {
			rep.Passed++
			rep.Domains[i].Passed++
		} else {
			c.Detail = r.Detail
		}
		if hasSanityEvidence(r.Exchange) {
			c.Evidence = []registry.Exchange{r.Exchange}
		}
		rep.Cases = append(rep.Cases, c)
	}
	rep.Support = rep.Total > 0 && rep.Passed == rep.Total
	return rep
}

func hasSanityEvidence(ex registry.Exchange) bool {
	return ex.HTTPStatus != 0 || len(ex.Request) > 0 || ex.Raw != "" || ex.Err != "" || ex.Finish != "" || len(ex.Usage) > 0
}

// CacheTTLJSONReport is one cache TTL/eviction probe run in JSON form.
type CacheTTLJSONReport struct {
	Model      string           `json:"model"`
	BaseURL    string           `json:"base_url"`
	APIFormat  string           `json:"api_format"`
	CaseID     string           `json:"case_id"`
	Design     string           `json:"design"`
	WarmWaitMS int64            `json:"warm_wait_ms"`
	TTLWaitMS  int64            `json:"ttl_wait_ms"`
	Probes     []CacheProbeJSON `json:"probes"`
	Verdict    string           `json:"verdict"`
	Reasons    []string         `json:"reasons,omitempty"`
	Failed     int              `json:"failed"`
	ElapsedMS  int64            `json:"elapsed_ms"`
}

// CacheTTLJSON converts a TTL/eviction report into machine-readable form.
func (r CacheTTLReport) CacheTTLJSON(model, baseURL, apiFormat string) CacheTTLJSONReport {
	j := CacheTTLJSONReport{
		Model:      model,
		BaseURL:    baseURL,
		APIFormat:  apiFormat,
		CaseID:     r.CaseID,
		Design:     "ttl",
		WarmWaitMS: r.WarmWait.Milliseconds(),
		TTLWaitMS:  r.TTLWait.Milliseconds(),
		Verdict:    r.Verdict,
		Reasons:    r.Reasons,
		Failed:     r.Failed,
		ElapsedMS:  r.Elapsed.Milliseconds(),
		Probes:     make([]CacheProbeJSON, 0, len(r.Probes)),
	}
	for _, p := range r.Probes {
		jp := CacheProbeJSON{
			Group:         p.Group,
			Phase:         p.Phase,
			Branch:        p.Branch,
			InputTokens:   p.InputTokens,
			Cached:        p.Cached,
			CacheWrite:    p.CacheWrite,
			HitObserved:   p.HitObserved,
			InputObserved: p.InputObserved,
			AssertOK:      p.AssertOK,
			TTFBMS:        p.TTFB.Milliseconds(),
			TTFTMS:        p.TTFT.Milliseconds(),
			TotalMS:       p.Total.Milliseconds(),
		}
		if p.Err != nil {
			jp.Error = p.Err.Error()
		}
		j.Probes = append(j.Probes, jp)
	}
	return j
}
