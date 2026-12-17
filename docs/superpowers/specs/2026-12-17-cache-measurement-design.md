# Cache measurement: AB group design, responses support, honest field accounting — design

Date: 2026-12-17
Status: draft, pending approval
Builds on: PR #27 (`fabfdd1`) — latency scenario suite, failure-aware stats,
content-only TTFT; PR #26 (`1957abb`) — probe matrix + baseline profiles.

## Intent

Close the cache-measurement gap identified against the reference
DeepSeek-V4.1-Flash test-tools package while keeping the existing
session-shaped cache test. The reference package measures prompt caching with
an independent-groups cold/warm design:

- per protocol 8 independent groups × 4 phases (`prewarm`, `warm1`, `cold`,
  `warm2`) = 32 requests, 96 across three protocols; serial, thinking
  disabled, fresh connection per request;
- each group has a unique random warm prefix and a unique cold prefix; 140
  synthetic prefix lines + `Return exactly CACHE_OK`; response asserted to be
  `CACHE_OK`; failures stay in the denominator;
- even groups run `prewarm→warm1→cold→warm2`, odd groups
  `prewarm→cold→warm1→warm2`; a wait after prewarm (3s) lets the cache build;
- explicit per-protocol usage mapping; a missing cache field is *missing*, not
  zero; Anthropic total-input semantics default to `unconfirmed` so token
  coverage is not auto-computed;
- per-phase stats: requests, hit-field observed/missing, hit requests,
  request hit rate, token coverage, timing;
- per-group warm-vs-cold TTFT delta median (only complete triples enter);
  cold-phase hits are cache pollution and must be flagged.

Our `cache` command answers a different, complementary question (a realistic
agent session with growing history) but lacks the controlled AB design,
responses support, field-missing accounting and explicit cold-pollution /
denominator contracts.

This round:

1. adds an opt-in `--design groups` mode to `cache` implementing the
   controlled groups design (streamed for TTFT, assertions, phase stats,
   warm−cold TTFT pairing, pollution flag);
2. adds `responses` cache support to both designs;
3. upgrades the default `session` design with honest field accounting
   (observed/missing, missing ≠ 0, verdict `inconclusive` when no hit field is
   reported), cold-turn pollution flag, and a total-input contract for
   token-weighted rates;
4. adds `--reasoning-effort` to `cache` (thinking off is opt-in, matching the
   latency scenarios precedent).

## Goals

- New opt-in `cache --design groups`:
  - per (format, model): `--groups` groups (default 8, allowed 1–50) × 4
    phases = `4 × groups` streamed requests, serial;
  - phases: `prewarm` (warm branch), `warm1` (warm), `cold` (cold), `warm2`
    (warm); even groups `prewarm, warm1, cold, warm2`, odd groups
    `prewarm, cold, warm1, warm2`;
  - per-run random namespace; warm/cold prompt prefix =
    `sha256(namespace:format:group:branch)` hex; prompt = prefix + `\n` + 140
    synthetic inventory lines (`\n`-joined) + `\nReturn exactly CACHE_OK.`;
  - wait `--cache-wait` (default 3s, >= 0) after each group's `prewarm` probe,
    context-aware;
  - every probe streams (TTFB/TTFT/Total recorded), caps generation at 300
    tokens, and asserts response content (trimmed) equals `CACHE_OK`;
  - usage extraction per protocol with hit-field observed/missing and
    input-field observed based on raw usage JSON key presence (a zero value is
    observed; an absent key is missing); token coverage computed only when the
    total-input contract is known (see below);
  - report per phase: requests, hit_field_observed, hit_field_missing,
    hit_requests, request_hit_rate (hits / observed), token_coverage (when
    known) with valid pair count, assertion passes, TTFB/TTFT/Total summaries
    with valid counts;
  - per-group pairing: `delta = mean(warm1.TTFT, warm2.TTFT) − cold.TTFT` for
    groups where warm1, cold and warm2 all have a non-zero TTFT; report
    independent_groups, paired_groups, and the signed median delta (nil when
    no paired group);
  - cold pollution: number of `cold` probes with `Cached > 0`, flagged in text
    and JSON;
  - failures: a failed probe records its error and the run continues (all
    groups stay accounted); failures count in `requests` and, when no usage
    was observed, in `hit_field_missing`; the command exits 1 when any probe
    failed or any assertion failed;
  - groups verdict: `cache observed` when any warm probe reported `Cached > 0`;
    `no cache observed` when at least one warm probe reported a hit field and
    none hit; `inconclusive` when no warm probe reported a hit field.
- Total-input contract:
  - chat and responses: `inclusive` automatically (input/prompt tokens include
    cached tokens);
  - messages: new `--messages-total-input unconfirmed|exclusive|inclusive`
    flag, default `unconfirmed`; `exclusive` means total input =
    `input_tokens + cache_read_input_tokens + cache_creation_input_tokens`,
    `inclusive` means total input = `input_tokens`; `unconfirmed` computes no
    token coverage / token-weighted rate. The contract is reported
    (`total_input_contract`) in every cache report.
- `responses` cache support in both designs: `Format().Cache` and
  `Format().CacheGroups` for responses; `--api-format all` now runs chat,
  responses and messages; explicit `--api-format responses` works.
- Session design (`--design session`, default) upgrades:
  - hit-field observed/missing per turn; missing ≠ zero; request-level hit
    rate uses observed warm turns; verdict `inconclusive` when no warm turn
    reported a hit field (new), preserving other verdict rules;
  - turn-1 `Cached > 0` flagged (`cold_turn_hit`);
  - token-weighted rates (session & warm) computed only over valid turn pairs
    (turn with hit field and input field observed) and a known contract
    (chat/responses inclusive; messages only with
    `--messages-total-input exclusive|inclusive`); valid-pair counts are
    reported and the rates are omitted when the contract is unconfirmed or no
    valid pair exists;
  - responses session (`responses:cache`) with stable instructions + tools +
    growing input history.
- `--reasoning-effort` flag on `cache` (same mapping as benchmark: chat
  `reasoning_effort`, responses `reasoning.effort`, messages `none` →
  `thinking: {"type":"disabled"}`); default empty (provider default);
  docs/skill recommend `--reasoning-effort none` to match the reference
  package's thinking-disabled cache measurement.
- `--no-stream` stays rejected for cache; session and groups each use a fixed
  streaming mode (session non-streamed, groups streamed) with a
  design-specific error message.
- Docs updated: README, `docs/design.md`, `.claude/skills/llm-api-test/SKILL.md`.

## Non-goals

- Replacing or removing the session design; changing the default design.
- Changing the session questions/prefix/tools.
- Per-protocol cache field path configuration (paths are fixed per protocol)
  beyond the messages total-input contract flag.
- A `--fresh-connection` flag for cache (keep-alive remains).
- TTL/eviction probing, configurable prefix line counts, or configurable
  group phase counts beyond 4.
- Auto-disabling thinking in cache requests.
- Retry logic; groups probes do not retry.

## Anti-goals

- Do not present an unconfirmed token denominator as a coverage number.
- Do not count a missing cache field as zero; do not turn "field never
  reported" into `no cache observed`.
- Do not hide cold-phase cache hits (pollution) or failed probes.
- Do not swap the default session design for the groups design.
- Do not add model/vendor-specific field paths; only protocol-standard usage
  fields.

## Current state (post PR #27)

- `cmd/cache.go`: `cache` with `--api-format all|chat|messages` (default
  chat), `--turns` 2..8 (default 8); rejects `--no-stream`; responses formats
  exit 2 ("has no cache test") and are skipped in `all`; timeout =
  `max(turns×120s, 10m)` (single-run formula).
- `registry.CacheTurn{Turn, PromptTokens, Cached, CacheWrite, Total, Err}`,
  `CacheCase.RunSession(ctx, model, turns, progress)`, `Format.Cache` (nil
  for responses).
- `chat.CacheCase`: system prompt `cases.CacheSystemPrompt` + 6 tools +
  growing history, non-streamed; `Cached` from `prompt_tokens_details` else
  `prompt_cache_hit_tokens` (value > 0; presence not tracked). Missing hit
  fields read as 0.
- `messages.CacheCase`: 3 `cache_control: ephemeral` breakpoints (system, last
  tool, newest message); `PromptTokens = input + read + creation`, `Cached =
  cache_read`, `CacheWrite = cache_creation`.
- `runner.RunCache`: session aggregates `SessionHitRate`, `WarmHitRate`,
  `RequestLevelHit` (warm hits / warm executed turns), `ColdTotal` (turn 1),
  `WarmTotalP50`, `Verdict` (`cache observed` if warm hits > 0; else
  `inconclusive` if failed turns > 0; else `no cache observed`).
- `runner/json.go`: `CacheJSONReport`/`CacheJSONTurn` (prompt/cached/written/
  miss/read%/total per turn; rates; verdict).
- `responses` client has no `CacheCase` and its `Usage` lacks
  `input_tokens_details`; responses `Format` has no `Cache`.
- `registry.Params` has `ReasoningEffort`; cache cases ignore it.

## Approaches

**A. AB group design + session upgrades + responses support (chosen).**
Add `--design groups` (opt-in, default stays session) implementing the
controlled design; add responses to both designs; fix session accounting
(hit-field presence, cold pollution, total-input contract); add
`--reasoning-effort` to cache.

**B. Session-only upgrades.** Responses support + accounting fixes in the
session design; no independent groups / pairing / pollution-controlled
measurement.

**C. Docs-only.** Document methodology differences; no code change.

A was chosen: the groups design is the strongest evidence for a supplier's
cache claim (unique prefixes, cold control, pollution detection, paired TTFT
benefit), while session stays the default for realistic multi-turn cache
behavior.

## Design

### 1. Group plan and prompts (`internal/cases/cache_groups.go`)

Constants:

- `CacheGroupPrefixLines = 140`
- `CacheGroupAnswer = "CACHE_OK"`
- phase names: `prewarm`, `warm1`, `cold`, `warm2`; branches: `warm`, `cold`.
  `prewarm`, `warm1`, `warm2` use the `warm` branch; `cold` uses the `cold`
  branch.

Functions:

```go
// CacheNamespace returns a fresh random run namespace (16 random bytes hex).
func CacheNamespace() string

// CacheGroupPhases returns the phase order for group g:
// even groups prewarm, warm1, cold, warm2; odd groups prewarm, cold, warm1,
// warm2.
func CacheGroupPhases(group int) []string

// CacheGroupPrompt builds the deterministic prompt for one group probe:
// sha256("<namespace>:<format>:<group>:<branch>") hex, a newline, 140
// inventory lines, then "\nReturn exactly CACHE_OK.".
func CacheGroupPrompt(namespace, format string, group int, branch string) string

// CacheGroupPlan returns the ordered probes for one format's group run
// (groups × 4 probes).
func CacheGroupPlan(format string, groups int, namespace string) []registry.CacheProbe
```

Inventory line `i` (0..139): `inventory_%04d: synthetic record code %d,
inert ledger entry %d.` with codes derived deterministically from `i`
(e.g. `i*31%997` and `i*13%991`). Prompt layout:

```
<64-char sha256 hex prefix>
inventory_0000: ...
...
inventory_0139: ...
Return exactly CACHE_OK.
```

`--cache-wait` waits after each group's `prewarm` probe (before the next
probe of that group), context-aware (`select` ctx done / timer).

### 2. Registry types and protocol probe cases

In `internal/registry/registry.go`:

```go
// CacheProbe describes one groups-design request.
type CacheProbe struct {
	Group  int
	Phase  string // prewarm | warm1 | cold | warm2
	Branch string // warm | cold
	Prompt string
}

// CacheProbeResult is one probe's observed outcome.
type CacheProbeResult struct {
	InputTokens   int    // raw provider input token count (prompt_tokens / input_tokens)
	Cached        int    // cache-hit tokens reported
	CacheWrite    int    // cache-write tokens reported
	HitObserved   bool   // provider reported a cache-hit field (value may be 0)
	InputObserved bool   // provider reported an input-token field
	Content       string // response text, used for the CACHE_OK assertion
	TTFB, TTFT, Total time.Duration
	Err           error
}

// CacheGroupCase sends one groups-design probe. All probes are streamed.
type CacheGroupCase interface {
	ID() string
	Desc() string
	RunProbe(ctx context.Context, model string, probe CacheProbe) *CacheProbeResult
}
```

- `Format` gains `CacheGroups func(Params) CacheGroupCase`; chat, responses
  and messages implement it. `Format.Cache` is also added for responses.
- Each `RunProbe`:
  - builds a streamed request with the probe prompt:
    - chat: user message, `stream: true`, `stream_options.include_usage`,
      `max_completion_tokens: 300`;
    - responses: `input: <prompt>`, `stream: true`,
      `max_output_tokens: 300`;
    - messages: user message carrying `cache_control: {"type":"ephemeral"}`
      (so Anthropic-style endpoints cache the prompt; gateways that ignore it
      fall back to automatic prefix caching), `max_tokens: 300`;
  - applies `Params.ReasoningEffort` when set (chat `reasoning_effort`,
    responses `reasoning.effort`, messages `none` →
    `thinking: {"type":"disabled"}`);
  - sends via the existing streaming client and fills timing from
    `res.Metrics` (partial timings preserved on mid-stream errors);
  - extracts usage values and field presence from the raw usage JSON (stream
    `res.Exchange.Usage`, or `usage` member of `res.Raw` when plain):
    - chat: input `prompt_tokens`; hit field observed if
      `prompt_tokens_details.cached_tokens` **or** `prompt_cache_hit_tokens`
      is present; cached = the present field's value (details first);
    - responses: input `input_tokens`; hit field observed if
      `input_tokens_details.cached_tokens` is present; cached from
      `input_tokens_details.cached_tokens`;
    - messages: input `input_tokens`; hit field observed if
      `cache_read_input_tokens` is present; cached = cache_read_input_tokens;
      write = cache_creation_input_tokens (0 when absent);
  - `Content = res.Content`; `Err` set on any request error.
  - Presence checks use the raw usage JSON (value `0` counts as observed;
    absent key is missing). Add a small JSON-path presence helper (location
    left to the builder).
- Responses `Usage` gains
  `InputTokensDetails *InputTokensDetails` with
  `CachedTokens int json:"cached_tokens"` (parsed in both plain and stream
  responses).
- A `CACHE_OK` assertion is evaluated by the runner: `strings.TrimSpace(content)
  == cases.CacheGroupAnswer` on a successful probe; failed probes count as
  assertion checked-but-not-passed (matching the latency scenario rules).

### 3. Groups runner, aggregation and verdict

`runner.RunCacheGroups(ctx, cc, model, format, groups, wait, contract, progress) CacheGroupsReport`
(or equivalent; names open to the builder):

- builds `cases.CacheGroupPlan(format, groups, cases.CacheNamespace())`,
  runs probes strictly sequentially, sleeping `wait` after each `prewarm`
  probe (context-aware), updating progress after each probe, and clearing the
  progress line at the end;
- records one observation per probe: group, phase, branch, input tokens,
  cached, cache write, hit_observed, input_observed, assert_ok, TTFB, TTFT,
  Total, error;
- applies the total-input contract:
  - chat / responses: `inclusive` — total = `InputTokens`;
  - messages `exclusive`: total = `InputTokens + Cached + CacheWrite`;
  - messages `inclusive`: total = `InputTokens`;
  - messages `unconfirmed`: no total, no token coverage.
  Token coverage is computed only over probes with `HitObserved &&
  InputObserved` and a known contract, as `Σ Cached / Σ total`.
- phase aggregates (display order `prewarm`, `warm1`, `cold`, `warm2`):
  `requests` (all attempted probes), `hit_field_observed`,
  `hit_field_missing` (= requests − observed), `hit_requests` (`Cached > 0`),
  `request_hit_rate = hit_requests / hit_field_observed` (0 when observed is
  0), `token_coverage` (nil when unknown / no pairs), `token_coverage_n`,
  assertion passes/checked, and TTFB/TTFT/Total summaries with valid counts
  (only non-zero observations; standard runner summary helpers);
- group pairing: for each group, if the `warm1`, `cold` and `warm2` probes
  all have `TTFT > 0`, append
  `delta = (TTFT(warm1) + TTFT(warm2))/2 − TTFT(cold)`. Report
  `independent_groups = groups`, `paired_groups = len(deltas)`, and the signed
  median of deltas (even count: average of the two middle values); nil when
  `paired_groups == 0`;
- pollution: `cold_pollution = count(cold probes with Cached > 0)`;
- failures: `Failed = count(probes with Err != nil)`;
  `AssertionChecked = len(probes)`; `AssertionPassed = count(assert_ok)`;
  exit code 1 when `Failed > 0` or `AssertionPassed < AssertionChecked`.
  A failed probe's partial observations (timings, raw usage) participate in
  the phase aggregates, pairing, coverage, hit counts and verdict wherever
  the observation exists — mirroring the benchmark timing convention; only
  absent observations count as missing;
- verdict: warm probes = `warm1` ∪ `warm2`:
  - any warm probe with `Cached > 0` → `cache observed`;
  - else if any warm probe has `HitObserved` → `no cache observed`;
  - else → `inconclusive`.

### 4. `cache --design groups` CLI and report

Flags on `cache`:

```
      --api-format string            all, chat, responses, messages (default "chat")
      --design string                session | groups (default "session")
      --turns int                    session turns, 2-8 (session design, default 8)
      --groups int                   groups per format, 1-50 (groups design, default 8)
      --cache-wait duration          wait after each prewarm probe (groups design, default 3s)
      --messages-total-input string  unconfirmed | exclusive | inclusive (default "unconfirmed")
      --reasoning-effort string      passed to chat/responses; messages none disables thinking
```

Validation (exit 2, clear messages):

- unknown `--design`, `--messages-total-input`, or `--api-format`;
- `--no-stream`: rejected for both designs with design-specific messages
  (session: existing "sessions are always non-streamed"; groups: group probes
  are always streamed for TTFT pairing);
- explicit wrong-design flags: `--design session` with `--groups` or
  `--cache-wait` changed; `--design groups` with `--turns` changed;
- range checks: turns 2..len(CacheQuestions), groups 1..50, cache-wait >= 0;
- responses is now a valid cache format (remove the "has no cache test"
  error and the skip in `all`).

Timeout: scale with total cache requests across formats/models and include
group waits: session `formats × models × turns`; groups
`formats × models × groups × 4`; upper bound `requests × 120s + waits`
(groups: `groups × cache-wait` per format/model run), with the 10-minute
floor. Extract a small testable helper.

Output: each (format, model) run prints its header and report, separated like
the other benchmark commands:

- session header unchanged (`turns=N`);
- groups header `design=groups  groups=N  cache_wait=3s`.

Groups text report:

```
  chat:cache-groups  (8 groups x 4 phases = 32 requests, streamed)
    Phase    reqs  hit obs/miss  hits  req hit%  token cov  TTFT p50  Total p50
    prewarm  8     8/0           0     0.0%      0.0%       1.2s      1.3s
    warm1    8     8/0           8     100.0%    98.8%      220ms     300ms
    cold     8     8/0           0     0.0%      0.0%       1.2s      1.3s
    warm2    8     8/0           8     100.0%    98.8%      210ms     290ms
    Warm-vs-cold TTFT: median -980ms over 8/8 paired groups
    Cold pollution: 0
    Assertion: 32/32
    Verdict: cache observed
    Failed: 0/32
    Elapsed: 12.4s
```

(`token cov` prints `n/a` when the contract is unconfirmed; the paired line
is omitted when `paired_groups == 0`; when `cold_pollution > 0` a warning
phrase is included.)

JSON: `CacheGroupsJSONReport` (one per format/model) with model/base_url/
api_format/case_id/design (`groups`), groups, total_input_contract, phases
(each: phase, requests, hit_field_observed, hit_field_missing, hit_requests,
request_hit_rate, token_coverage (omitempty), token_coverage_pairs, valid
{ttfb,ttft,total}, ttfb/ttft/total stats), probes (each: group, phase, branch,
input_tokens, cached, cache_write, hit_observed, input_observed, assert_ok,
ttfb_ms, ttft_ms, total_ms, error), independent_groups, paired_groups,
warm_minus_cold_ttft_ms (signed, omitempty when nil), cold_pollution,
assertion {checked, passed}, failed, verdict, elapsed_ms. The `-o` file is a
flat array of the report type for the selected design (session writes
`CacheJSONReport` entries, groups writes `CacheGroupsJSONReport` entries).

### 5. Session design upgrades

- `responses:cache`: non-streamed session mirroring chat: stable
  `instructions` = `cases.CacheSystemPrompt`, the 6 tools in the responses
  wire shape (`type: "function"`, name/description/parameters), and a growing
  `input` history of user/assistant messages; `max_output_tokens: 300`;
  per-turn usage `input_tokens` + `input_tokens_details.cached_tokens`.
  `responses.Format().Cache` added; `--api-format all` runs chat, responses
  and messages.
- `CacheTurn` redesign (both designs' formats fill raw observations):

```go
type CacheTurn struct {
	Turn          int
	InputTokens   int  // raw provider input-token field (prompt_tokens / input_tokens)
	Cached        int  // cache-hit tokens reported
	CacheWrite    int  // cache-write tokens reported
	HitObserved   bool // provider reported a cache-hit field this turn
	InputObserved bool // provider reported an input-token field this turn
	Total         time.Duration
	Err           error
}
```

  Format sessions fill `HitObserved`/`InputObserved` from raw usage JSON
  presence exactly as in §2. A failed turn aborts the session as today.
- `runner.RunCache` takes the messages total-input contract and computes:
  - observed/missing counts over non-failed turns (`HitObserved`,
    `HitMissing`); `WarmObserved` (warm turns with hit field);
  - `RequestLevelHit = WarmHits / WarmObserved` (0 when WarmObserved is 0);
  - valid token pairs: non-failed turns with `HitObserved && InputObserved`;
    `TokenPairs` / `WarmTokenPairs` count them; per-turn derived prompt total
    exists only when the contract is known **and** `InputObserved` (chat/
    responses inclusive; messages inclusive; messages exclusive also requires
    `HitObserved` because cached/write are part of the total); per-turn miss
    exists only when the contract is known, `InputObserved` and
    `HitObserved`;
  - `SessionHitRate` / `WarmHitRate` are computed only over valid pairs (all
    pairs / warm pairs) with a known contract as `Σ Cached / Σ derived total`;
    they are nil/omitted when the contract is unconfirmed or the respective
    pair count is 0;
  - `Sums`: `InputTokensTotal` = Σ raw input tokens over `InputObserved`
    turns; `CachedTokensTotal` = Σ cached over `HitObserved` turns;
    `PromptTokensTotal` = Σ derived totals (omitted when unknown);
  - `ColdTurnHit = turn 1 had Cached > 0` (pollution flag);
  - failed turns abort the session (existing behavior) and are excluded from
    observed/pair counts;
  - verdict: warm hits > 0 → `cache observed`; else if `WarmObserved == 0` →
    `inconclusive`; else if `FailedTurns > 0` → `inconclusive`; else `no
    cache observed`.
- Session text report:
  - contract known: existing table/rates (`prompt` total derived, `miss`,
    `read%`, session/warm hit rates) plus observed/missing and cold-hit lines;
    values that depend on a missing input/hit field render as `-`; when a
    token rate has no valid pairs it renders `n/a (no turns with hit + input
    fields observed)`;
  - contract unconfirmed (messages default): table shows raw `input` tokens
    (`cached`/`written` render `-` when the hit field is missing), no derived
    total/miss/read%; token-weighted rates replaced by a line
    `Token coverage: n/a (messages total_input unconfirmed; pass
    --messages-total-input exclusive|inclusive)`; request-level hit rate and
    observed/missing counts still shown.
- Session JSON: `CacheJSONReport` adds `design` (`session`),
  `total_input_contract`, `hit_observed`, `hit_missing`, `warm_observed`,
  `cold_turn_hit`, `token_pairs`, `warm_token_pairs`, `input_tokens_total`;
  `prompt_tokens_total` is omitted when unknown; `session_token_hit_rate` /
  `warm_token_hit_rate` are omitted when nil (unconfirmed contract or no
  valid pairs); `CacheJSONTurn` adds `input_tokens`, `input_observed`,
  `hit_observed`, with `prompt_tokens`/`miss` omitted when unavailable and
  `cached`/`cache_write` kept as raw values (0 with `hit_observed: false`
  when the hit field was missing).
- Session questions/prefix/tools unchanged; default turns 8 and validation
  unchanged.

### 6. `--reasoning-effort` on cache

- Add the flag (same name/semantics as benchmark/latency) and pass
  `Params.ReasoningEffort` into both cache designs' request builders: chat
  sets `reasoning_effort`, responses sets `reasoning.effort`, messages maps
  `none` to `thinking: {"type":"disabled"}` (other values ignored).
- Default stays empty (provider default). Docs/skill state that the reference
  package runs cache requests with thinking disabled and recommend
  `--reasoning-effort none` (especially when a reasoning model's thinking
  would consume the 300-token answer cap).

### 7. Documentation

- `README.md`: cache section documents `--design groups` (mechanics, flags,
  sample output, verdict/pollution, token coverage contract), responses
  support, session contract/missing-field behavior, `--reasoning-effort`,
  cost of a groups run (8 groups × 4 phases per format = 32 requests; 96
  across three formats).
- `docs/design.md`: cache section rewritten/expanded: group plan/prompts,
  probe interfaces, stats/verdict definitions, session changes, JSON schemas,
  flag validation/timeout.
- `.claude/skills/llm-api-test/SKILL.md`: cache command examples for both
  designs, cost rows, reading-results guidance (missing fields, contract,
  pollution, paired TTFT delta), differences vs the reference package
  (session default, nearest-rank, keep-alive, explicit
  `--reasoning-effort none`).

### 8. Verification

- `internal/cases`: group phases order (even/odd), prefix determinism and
  uniqueness (different namespace/format/group/branch), prompt line count and
  suffix, `CacheNamespace` non-empty.
- `internal/runner`: groups aggregation (hit observed/missing, request hit
  rate, token coverage under inclusive/exclusive/unconfirmed, phase summaries,
  assertion/failure counts, paired TTFT median incl. even count and skipped
  incomplete triples, pollution count, verdict table); session aggregation
  updates (missing fields, verdict inconclusive on no observed fields,
  cold-turn hit, contract-known vs unconfirmed rates); JSON/text for both.
- `internal/chat`, `internal/responses`, `internal/messages`: probe request
  shapes (stream true, usage options, messages cache_control, reasoning
  effort mapping), usage extraction with present-zero vs absent hit fields,
  responses `input_tokens_details` parsing, responses cache session growth
  and usage mapping, session `HitObserved` presence.
- `internal/cmd`: mock server extended for groups (streams `CACHE_OK` and
  returns per-phase cached usage: warm phases hit, cold phases 0) and
  responses cache session; e2e tests for groups default (8 groups × 4 phases
  per format, wait override `--cache-wait 0` or tiny), `--groups 2`,
  `--api-format all` (3 formats), assertion failure exit 1, probe error
  continues and exits 1, pollution flag; session e2e with responses and
  `--messages-total-input` variants; flag validation (design conflicts,
  --no-stream per design, ranges, messages contract values); timeout helper.
- `make verify` and `go test -count=1 ./...` green before code commits.

## Calls made by the designer (check these while reading)

1. **Session stays the default design**; groups is `--design groups`
   (opt-in). Session questions/prefix/tools unchanged.
2. **Groups defaults**: 8 groups (1–50), 4 phases, `--cache-wait` 3s, serial,
   streamed; 300-token generation cap; even/odd phase order swap; wait only
   after `prewarm`.
3. **Self-written prompts**: 140 inventory lines + `\nReturn exactly
   CACHE_OK.`; prefix is sha256(namespace:format:group:branch) hex; namespace
   random per (format, model) run.
4. **Assertions**: every groups probe asserts trimmed content == `CACHE_OK`;
   assertion failure counts as checked-not-passed and exits 1. Session turns
   have no content assertion (unchanged).
5. **Groups failures continue** (no abort); failed probes count in requests
   and (without usage) in hit_field_missing; `Failed` and assertion counts
   drive exit 1.
6. **Field presence from raw usage JSON**: zero value = observed; absent key
   = missing. Chat hit observed = either `prompt_tokens_details.cached_tokens`
   or `prompt_cache_hit_tokens` present. Token coverage / token-weighted rates
   only over valid pairs (hit+input observed) and a known contract; session
   valid-pair counts (`token_pairs`, `warm_token_pairs`) are reported and the
   rates are omitted when the contract is unconfirmed or no pair exists.
7. **Total-input contract**: chat/responses inclusive automatically; messages
   `--messages-total-input` default unconfirmed; exclusive/inclusive opt-in;
   `total_input_contract` recorded in both designs.
8. **Paired TTFT delta**: groups with all three of warm1/cold/warm2 TTFT > 0;
   delta = (warm1+warm2)/2 − cold; signed median (even: average of middles);
   nil when no pairs; `independent_groups` = groups.
9. **Pollution**: groups `cold_pollution` count; session `cold_turn_hit` bool;
   both surfaced in text and JSON; verdicts unchanged by pollution (flag
   only).
10. **Groups verdict**: warm hit observed? hit>0 → cache observed; observed
    fields but no hits → no cache observed; no warm hit field observed →
    inconclusive.
11. **Session verdict** adds `WarmObserved == 0 → inconclusive` before the
    existing failed-turns check; request-level hit rate uses WarmObserved as
    denominator.
12. **Session text/JSON under unconfirmed messages**: raw input tokens only,
    no derived prompt/miss/read%, token-weighted rates omitted (nil) with a
    n/a note; request-level hit rate, observed/missing counts, pair counts and
    raw token totals (`input_tokens_total`, `cached_tokens_total`) still
    shown. Per-turn derived `prompt_tokens`/`miss` are also omitted when the
    contract is known but the input/hit field was not observed.
13. **`--reasoning-effort` opt-in** on cache (same mapping as benchmark);
    default provider default; docs recommend `none` to match the reference.
14. **`--no-stream` rejected for both designs** with design-specific messages;
    session fixed non-streamed, groups fixed streamed.
15. **Design-specific flags validated**: `--turns` only with session;
    `--groups`/`--cache-wait` only with groups (explicit use with the wrong
    design exits 2).
16. **responses cache support** uses `instructions` + tools +
    growing input history; usage `input_tokens_details.cached_tokens`;
    `--api-format all` covers three formats and explicit responses works.
17. **Timeout** scales with total cache requests across formats/models and
    includes group waits; 10-minute floor; extracted helper for testing.
18. **Failed groups probes' partial observations participate** in phase
    aggregates, pairing, coverage, hit counts and verdict wherever observed
    (timings > 0, usage field present), mirroring the benchmark timing
    convention; only absent observations are missing. Failure/assertion
    counts still drive exit 1.
19. **Session per-turn missing-field display**: `cached`/`written` render `-`
    (and carry `hit_observed: false`) when no hit field was reported; derived
    `prompt`/`miss`/`read%` render `-` when the contract/input/hit field is
    unavailable.

## Open items left to the builder

- Location/name of the raw usage JSON path-presence helper (e.g.
  `httpx.JSONPathPresent`) and raw usage extraction per format.
- Exact responses cache-session request shape (instructions/tools/input
  history item encoding) and whether responses stream usage keeps
  `input_tokens_details` (verify in tests).
- Exact wording of validation/error messages and the text report column
  widths/labels (behavior and fields are pinned above).
- Mock server behavior for groups in `internal/cmd/cmd_test.go`: per-phase
  usage (warm phases cached tokens, cold 0), streaming `CACHE_OK`, and a
  switch to force assertion/transport failures for the failure tests.
- `CacheGroupsReport`/JSON struct field placement and helper naming.
- Whether group probes reuse `cacheTurns`/session constants or define
  `cacheProbeMaxTokens = 300` / `cacheMaxTokens = 300`.
