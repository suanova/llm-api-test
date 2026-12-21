// Package registry defines the extension points for API formats: the format
// descriptor, the compatibility-case and benchmark-case interfaces, and the
// result and metrics types shared by the runner and the format packages
// (chat, responses, messages).
package registry

import (
	"context"
	"io"
	"time"

	"llm-api-test/internal/config"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/profile"
)

// CompatVerdict is the outcome state of one compatibility case.
type CompatVerdict string

const (
	VerdictPass         CompatVerdict = "PASS"
	VerdictFail         CompatVerdict = "FAIL"
	VerdictInconclusive CompatVerdict = "INCONCLUSIVE"
	VerdictNotRun       CompatVerdict = "NOT_RUN"
)

// CompatIntent classifies what a compatibility case asserts.
type CompatIntent string

const (
	IntentPositive CompatIntent = "positive"
	IntentNegative CompatIntent = "negative"
	IntentProbe    CompatIntent = "probe"
)

// CompatResult is the outcome of a single compatibility test.
type CompatResult struct {
	Verdict   CompatVerdict
	Detail    string
	Raw       string // response body, shown with --verbose
	Exchanges []Exchange
}

// Pass reports whether the verdict is PASS.
func (r *CompatResult) Pass() bool { return r.Verdict == VerdictPass }

// CompatCase is one compatibility test. The first case of a format is the
// basic test: when it fails, the runner skips the remaining cases.
type CompatCase interface {
	ID() string   // e.g. "chat:seed"
	Name() string // e.g. "seed"
	Desc() string
	Intent() CompatIntent
	Run(ctx context.Context, model string) *CompatResult
}

// Metrics captures timing and token data from a single benchmark request.
// TTFB, TTFT, and TPOTs are only measured for streamed requests.
type Metrics struct {
	TTFB             time.Duration
	TTFT             time.Duration
	Total            time.Duration
	TPOTs            []time.Duration // time between consecutive content chunks
	CompletionTokens int
	PromptTokens     int
	CachedTokens     int  // prompt tokens served from cache, when the provider reports them
	CacheWriteTokens int  // cache-write tokens (messages cache_creation_input_tokens), when reported
	HitObserved      bool // provider reported a cache-hit field (a reported 0 counts as observed)
	InputObserved    bool // provider reported an input-token field
	Terminal         bool // stream reached a protocol terminal state (not a mid-stream cut)
	ReasoningTokens  int  // reasoning subset of CompletionTokens, when the provider reports it
	ContentBytes     int
	Chunks           int
	Err              error // non-nil when the request failed
	// Content is the response text, used by the runner's answer check and
	// cleared before the sample is stored.
	Content string
	// Started is the request start time, filled by the benchmark runner.
	Started time.Time
	// Asserted reports whether an answer check was requested for this sample;
	// AssertOK reports whether the answer matched (meaningful only when
	// Asserted).
	Asserted bool
	AssertOK bool
	// Conn is the httptrace connection-level observation for this request.
	Conn httpx.ConnSnapshot
}

// BenchmarkPrompt is one benchmark request's prompt plus an optional answer
// check. Check is nil for runs without assertions.
type BenchmarkPrompt struct {
	Text  string
	Check func(content string) bool
}

// BenchmarkCase is one benchmark scenario; a format provides exactly one.
type BenchmarkCase interface {
	ID() string
	Desc() string
	Run(ctx context.Context, model, prompt string) *Metrics
}

// GatePrompt is one TTFT-gate request: a shared cacheable prefix and a
// per-request unique tail.
type GatePrompt struct {
	Prefix string
	Suffix string
}

// GateCase runs one streamed TTFT-gate request. Formats decide where the
// cacheable prefix goes (messages uses a cached system block).
type GateCase interface {
	ID() string
	Desc() string
	RunGate(ctx context.Context, model string, p GatePrompt) *Metrics
}

// SanityResult is one quality-sanity prompt's answer and evidence.
type SanityResult struct {
	Content  string
	Exchange Exchange
	Err      error
}

// SanityCase runs one non-streamed quality-sanity prompt with thinking off.
type SanityCase interface {
	RunSanity(ctx context.Context, model, prompt string) *SanityResult
}

// SemanticKind selects one parameter-semantics observation request.
type SemanticKind string

const (
	SemanticReasoningLow    SemanticKind = "reasoning-low"
	SemanticReasoningHigh   SemanticKind = "reasoning-high"
	SemanticTemperatureZero SemanticKind = "temperature-0"
	SemanticTemperatureHigh SemanticKind = "temperature-1"
	SemanticTopPLow         SemanticKind = "top_p-low"
)

// SemanticRequest describes one semantic observation request.
type SemanticRequest struct {
	Kind   SemanticKind
	Prompt string
}

// SemanticResult is one non-streamed semantic observation response.
type SemanticResult struct {
	Content  string
	Exchange Exchange
	Err      error
}

// SemanticCase runs one non-streamed request for the opt-in parameter
// semantics observation suite (reasoning effort and sampling behavior).
type SemanticCase interface {
	ID() string
	Desc() string
	RunSemantic(ctx context.Context, model string, req SemanticRequest) *SemanticResult
}

// CacheTurn is the observation from one session turn.
type CacheTurn struct {
	Turn          int
	InputTokens   int  // raw provider input tokens (prompt_tokens / input_tokens)
	Cached        int  // tokens served from cache (read)
	CacheWrite    int  // tokens written to cache; 0 for chat (automatic cache)
	HitObserved   bool // provider reported a cache-hit field this turn
	InputObserved bool // provider reported an input-token field this turn
	Total         time.Duration
	Err           error // non-nil: turn failed, session aborts
}

// CacheCase is one simulated agent session. Turns are strictly sequential:
// each turn grows the conversation history, mirroring real agent usage.
// The session stops at the first failed turn. progress, when non-nil, is
// called with the number of completed turns after each turn.
type CacheCase interface {
	ID() string
	Desc() string
	RunSession(ctx context.Context, model string, turns int, progress func(done int)) []CacheTurn
}

// CacheProbe describes one groups-design cache request.
type CacheProbe struct {
	Group  int
	Phase  string // prewarm | warm1 | cold | warm2
	Branch string // warm | cold
	Prompt string
}

// CacheProbeResult is one groups-design probe's observed outcome.
type CacheProbeResult struct {
	InputTokens       int    // raw provider input token count (prompt_tokens / input_tokens)
	Cached            int    // cache-hit tokens reported
	CacheWrite        int    // cache-write tokens reported
	HitObserved       bool   // provider reported a cache-hit field (value may be 0)
	InputObserved     bool   // provider reported an input-token field
	Content           string // response text, used for the CACHE_OK assertion
	TTFB, TTFT, Total time.Duration
	Err               error
}

// CacheGroupCase sends one groups-design probe; all probes are streamed.
type CacheGroupCase interface {
	ID() string
	Desc() string
	RunProbe(ctx context.Context, model string, probe CacheProbe) *CacheProbeResult
}

// TotalInputContract says how cached tokens relate to the reported input count.
type TotalInputContract string

const (
	ContractInclusive   TotalInputContract = "inclusive"   // input count includes cache reads/writes
	ContractExclusive   TotalInputContract = "exclusive"   // input count excludes cache reads/writes
	ContractUnconfirmed TotalInputContract = "unconfirmed" // semantics unknown; no coverage
)

// SoakClass is the coarse outcome of one soak turn (design.md "soak").
type SoakClass string

const (
	SoakOK      SoakClass = "ok"      // request completed, stream ended with its completion marker
	SoakConn    SoakClass = "conn"    // transport-level failure (connection reset, refused, EOF)
	SoakTimeout SoakClass = "timeout" // the per-turn budget expired
	SoakStall   SoakClass = "stall"   // the stream produced no event for the stall window
	SoakDropped SoakClass = "dropped" // stream ended before its completion marker (mid-stream cut)
	SoakHTTP429 SoakClass = "http-429"
	SoakHTTP5xx SoakClass = "http-5xx"
	SoakHTTP4xx SoakClass = "http-4xx"
	SoakOther   SoakClass = "other"
)

// SoakTurn is the observation from one soak turn.
type SoakTurn struct {
	Turn  int
	Long  bool // used the long generation budget
	Class SoakClass
	Err   error // set when Class != SoakOK
	Total time.Duration
	Conn  httpx.ConnSnapshot // httptrace connection-level observation
}

// SoakCase is one format's soak turn: a short streamed request that must run
// to its completion marker. Soak turns are independent (no history), so the
// runner keeps going after a failed turn. Stall is the no-data watchdog
// window; the turn must classify itself when it fires. long selects a larger
// generation budget so the stream stays open longer.
type SoakCase interface {
	ID() string
	Desc() string
	RunTurn(ctx context.Context, model string, long bool, stall time.Duration) *SoakTurn
}

// Params carries run-wide settings into format construction.
type Params struct {
	Config *config.Config
	Stream bool
	Debug  io.Writer // receives --http-debug dumps
	// MaxOutputTokens caps generation per benchmark request; 0 selects the
	// format default (4096). Set by the --max-output-tokens flag.
	MaxOutputTokens int
	// ReasoningEffort is passed to reasoning-capable benchmark formats
	// (chat reasoning_effort, responses reasoning.effort); empty leaves the
	// provider default. Set by the --reasoning-effort flag. For messages,
	// "none" maps to thinking {"type":"disabled"}.
	ReasoningEffort string
	// FreshConnection disables connection reuse for benchmark requests.
	FreshConnection bool
	// Profile is the reviewed baseline profile bound to probe cases, or nil
	// when probes run in observation-only mode.
	Profile *profile.Profile
}

// Format describes one API format (chat, responses, messages). The format
// packages build their cases from Params.
type Format struct {
	Name        string
	Desc        string
	Cases       func(Params) []CompatCase // ordered: basic first
	Benchmark   func(Params) BenchmarkCase
	Gate        func(Params) GateCase       // nil when the format has no gate scenario
	Sanity      func(Params) SanityCase     // nil when the format has no quality-sanity prompt
	Semantics   func(Params) SemanticCase   // nil when the format has no semantic observation suite
	Cache       func(Params) CacheCase      // nil when the format has no cache test
	CacheGroups func(Params) CacheGroupCase // nil when the format has no groups cache test
	Soak        func(Params) SoakCase       // nil when the format has no soak test
}
