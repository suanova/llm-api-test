# Latency measurement scenarios + failure-aware stats — design

Date: 2026-12-17
Status: draft, pending approval
Builds on: PR #26 (`1957abb`) — probe matrix + baseline profiles; PR #25
(`be993f4`) — verdict/intent/exchange model.

## Intent

Close the latency-measurement gap identified against the reference
DeepSeek-V4.1-Flash test-tools package. That package measures latency with a
controlled workload (three fixed scenarios, deterministic expected answers,
serial, thinking disabled, a fresh HTTPS connection per request) and reports
failure-aware statistics (attempts, valid/missing counts, slow-request
thresholds with both denominators, per-request UTC timestamps).

`llm-api-test latency` already reports TTFB/TTFT/Total percentiles and a
per-request `requests[]` JSON array, but it has no scenario suite, no answer
assertion, drops failed samples (and their observed timings) from every
summary, has no valid/missing or slow-request accounting, and reuses
keep-alive connections. Its TTFT definition also differs by protocol (chat
counts `reasoning_content`, responses/messages count only answer text).

This round brings the tool to measurement parity for supplier acceptance:

- an opt-in three-scenario suite on `latency` (short, long-input, long-output)
  with self-written deterministic prompts and answer assertions;
- failure-aware statistics on every benchmark run (valid/missing counts, slow
  TTFT thresholds, UTC timestamps, preserved partial observations);
- measurement controls (`--fresh-connection`, thinking disabled on messages,
  and one content-only TTFT definition across the three protocols).

Baseline-vs-supplier comparison stays a skill-side side-by-side workflow on
the two `-o` JSON reports; no new in-tool comparison is added.

## Goals

- `internal/cases/scenarios.go`: three fixed latency scenarios with stable
  names `short`, `long-input`, `long-output`:
  - `short`: short input, short deterministic integer answer;
  - `long-input`: 180-line reference prefix + the short task;
  - `long-output`: expects a JSON array `[1..100]`.
  - Each sample index `n` gets distinct prompt text (different operands /
    sample number) so successive requests cannot hit each other's prompt
    cache; each scenario has a deterministic answer check.
- `latency --scenario short|long-input|long-output|all`: opt-in scenario mode.
  Without `--scenario` the current pong benchmark is unchanged. In scenario
  mode:
  - one benchmark run per (format, model, scenario) with its own text block
    and JSON report entry;
  - default load 20 iterations × 1 concurrency (serial), overridable with
    explicit `--iterations` / `--concurrency`;
  - every request carries an answer check; the report shows
    `Assertion: passed/checked`; assertion failures are reported separately
    from transport failures and make the command exit 1;
  - `--scenario` conflicts with `--input-tokens`, `--prompt-salt`, and rate
    mode (`--rps` / `--duration`) — exit 2.
- Failure-aware stats for all benchmark runs, wave and rate mode:
  - a failed request contributes any TTFB/TTFT/Total it had already observed
    (mid-stream failure) to the timing summaries; token/throughput aggregates
    remain success-only;
  - report valid observation counts for TTFB/TTFT/Total (denominator =
    `total_requests`);
  - slow-TTFT counts at `>5s`, `>10s`, `>20s` (valid TTFT denominator and
    all-requests denominator);
  - UTC start/finish timestamps on the report and per-request start
    timestamps in `requests[]`.
- Measurement controls:
  - `--fresh-connection` on `latency` and `throughput`: disable keep-alive so
    each request opens a new connection (client-side latency including
    TCP/TLS); recorded in the report;
  - `--reasoning-effort none` on messages sends `thinking: {"type":
    "disabled"}` (other effort values still do nothing for messages);
  - TTFT is the first **content** delta on all three protocols: chat no
    longer counts `reasoning_content` toward TTFT, TPOT chunk gaps, `Chunks`
    or `ContentBytes` (it is still accumulated into `ReasoningContent` and
    usage-derived `ReasoningTokens` stays).
- JSON report additions (all additive; existing fields keep their meaning):
  `scenario`, `started_at`, `finished_at`, `fresh_connection`, `valid`
  (`ttfb`/`ttft`/`total`), `slow` (`gt_5s`/`gt_10s`/`gt_20s`), `assertion`
  (`checked`/`passed`); per-request `started_at` and `answer_ok`.
- Text report additions: a `Valid:` line, a `Slow:` line (streamed runs), an
  `Assertion:` line (scenario runs); scenario header line.
- README, `docs/design.md` and the llm-api-test skill document the scenario
  suite, the new flags/fields, and the definition differences against the
  reference package (keep-alive reuse by default, nearest-rank percentiles,
  content-only TTFT).

## Non-goals

- `--scenario` on `throughput`; scenario presets for throughput.
- A `first_token` (first output token including reasoning) metric; only the
  content-only TTFT unification is done.
- Changing the percentile algorithm (nearest-rank stays; the reference
  package's linear interpolation is not adopted).
- Per-10-request window statistics as report fields (`requests[]` with
  timestamps and serial order suffices to derive them).
- Synthesizing an elapsed `Total` for requests that failed before any
  response arrived.
- Changing default benchmark behavior other than the additive report lines
  and content-only TTFT.
- Budget guards, request caps, or in-tool baseline diff.
- `thinking`/reasoning payloads for chat beyond the existing
  `--reasoning-effort` pass-through.

## Anti-goals

- Do not copy the reference package's exact prompt strings or bake
  DeepSeek-specific fields into scenario requests; prompts are self-written
  equivalents.
- Do not count a wrong or missing answer as a valid sample silently: the
  assertion result is reported and fails the command.
- Do not drop observed timings of failed requests, and do not hide failed
  attempts from the denominators.
- Do not change existing case IDs, compatibility output, cache or soak
  behavior.

## Current state (post PR #26)

- `registry.BenchmarkCase` is
  `Run(ctx context.Context, model, prompt string) *Metrics`; one benchmark
  case per format (`chat:benchmark`, `responses:benchmark`,
  `messages:benchmark`).
- `registry.Metrics{TTFB, TTFT, Total, TPOTs, CompletionTokens, PromptTokens,
  CachedTokens, ReasoningTokens, ContentBytes, Chunks, Err}`.
- `registry.Params{Config, Stream, Debug, MaxOutputTokens, ReasoningEffort,
  Profile}`; format `Benchmark` constructors build clients with
  `&http.Client{}` (default keep-alive reuse).
- `runner.RunBenchmark` runs `iterations` waves of `concurrency` requests;
  `runner.RunRate` offers requests open-loop; both call `aggregate`.
- `aggregate` excludes every sample with `Err != nil` from all summaries
  (and `BenchmarkCase.Run` replaces the client's partial metrics with a bare
  `&Metrics{Err: err}`, so partial timings are lost). Summaries use
  nearest-rank percentiles (p50/p90/p95/p99/min/max); `BenchmarkReport` /
  `FormatBenchmarkReport` / `BenchmarkJSONReport` / `RequestJSON` carry no
  valid counts, slow counts, assertion, or UTC timestamps.
- `internal/cases`: `PongPrompt`, `LongPrompt`, `FillerPrompt`,
  `FillerPromptSalt`.
- `cmd/benchmark.go`: `latency` (10×5, pong) and `throughput` (3×3, long
  prompt) share `benchOpts` / `addBenchmarkFlags`; `--input-tokens`,
  `--prompt-salt`, `--max-output-tokens`, `--reasoning-effort` (chat
  `reasoning_effort`, responses `reasoning.effort`), `--rps/--duration/
  --max-in-flight`; `--no-stream` is a persistent root flag.
- `chat/stream.go` counts `delta.Content` **or** `delta.ReasoningContent`
  for TTFT, TPOTs, `Chunks` and `ContentBytes`; `responses/stream.go` counts
  only `response.output_text.delta`; `messages/stream.go` counts only
  `text_delta` (`thinking_delta` only accumulates into blocks).

## Approaches

**A. Full alignment (chosen).** Scenario suite + answer assertions +
failure-aware stats + measurement controls (fresh connection, messages
thinking off, content-only TTFT). Existing default `latency`/`throughput`
behavior stays; new work is opt-in flags/fields, plus the TTFT semantic fix.

**B. Stats-only.** Fix failure accounting, valid/missing/slow counts and
timestamps without adding scenarios or assertions; scenarios remain manual
flag compositions (`--input-tokens`, `--max-output-tokens`).

**C. Docs-only.** Document how to approximate the reference methodology with
existing flags and note the differences; no code change.

B leaves the controlled-workload and answer-validity gap open (the main
value of the reference methodology); C changes nothing. A is the chosen
scope.

## Design

### 1. Scenario definitions (`internal/cases/scenarios.go`)

```go
// Scenario is one fixed latency workload with a deterministic answer. n is
// the 0-based sample index: successive requests carry distinct task
// instances so they cannot hit each other's prompt cache.
type Scenario struct {
    Name   string // "short" | "long-input" | "long-output"
    Prompt func(n int) string
    Check  func(n int, content string) bool
}

// Scenarios returns the three scenarios in report order.
func Scenarios() []Scenario

// ScenarioByName returns the named scenario.
func ScenarioByName(name string) (Scenario, bool)
```

Exact workload definitions (self-written equivalents of the reference
package's three scenarios):

- `short`:
  - prompt: `Latency sample %02d. Compute %d plus %d and reply with only the integer.`
    with `%d` = `31+n`, `17+n`
  - check: `strings.TrimSpace(content) == strconv.Itoa(48+2*n)`
- `long-input`:
  - prompt: 180 lines `reference_%03d: immutable material code %d.`
    (`i` from 0 to 179, code `i*31%997`), joined by `\n`, then `\n` + the
    `short` prompt for the same `n`
  - check: same integer check
- `long-output`:
  - prompt: `Latency sample %02d. Reply with a JSON array of every integer from 1 through 100 in order, using no markdown or other text.`
  - check: `strings.TrimSpace(content)` parsed with `encoding/json` into
    `[]int`, equal to `[1..100]` (whitespace formatting is irrelevant;
    markdown fences or extra text fail)

Scenario order: `short`, `long-input`, `long-output`. `Scenarios()` returns
them in that order. `all` is a CLI shorthand for all three; comma lists are
not supported.

### 2. Runner interface and assertion evaluation

New `registry` type (the `BenchmarkCase.Run` signature is unchanged):

```go
// BenchmarkPrompt is one request's prompt plus an optional answer check.
type BenchmarkPrompt struct {
    Text  string
    Check func(content string) bool // nil = no assertion
}
```

- `RunBenchmark` / `runWaves` / `RunRate` take
  `promptOf func() registry.BenchmarkPrompt` instead of `func() string`.
  Existing callers wrap their fixed/salted string as
  `registry.BenchmarkPrompt{Text: ...}`. The runner calls
  `bc.Run(ctx, model, p.Text)` and evaluates `p.Check` itself.
- `registry.Metrics` gains:
  - `Content string` — response text, used for the answer check and cleared
    by the runner after evaluation (never serialized);
  - `Started time.Time` — request start, set by the runner just before
    invoking `Run`;
  - `Asserted bool`, `AssertOK bool` — set by the runner when
    `prompt.Check != nil`: `Asserted = true`, `AssertOK = check(m.Content)
    && m.Err == nil` (a failed request is checked but not passed).
- Each format's `BenchmarkCase.Run`:
  - on success: copies `res.Content` into `m.Content` and returns
    `&res.Metrics`;
  - on error: returns the client's partial `res.Metrics` with `Err` set when
    `res != nil` (so a mid-stream failure keeps its observed TTFB/TTFT/Total),
    falling back to `&Metrics{Err: err}` only when `res == nil`.
- The runner evaluates the check and clears `Metrics.Content` before storing
  the sample, so `Samples` / JSON never retain answer text.
- `Metrics.Content` is not added to `RequestJSON`; only `answer_ok` is.

### 3. Failure-aware statistics (`internal/runner`)

`aggregate` changes:

- Timing summaries (`TTFB`, `TTFT`, `Total`) collect every non-zero
  observation from **all** samples, including samples with `Err != nil`.
  Existing fields keep their meaning; `Failed` / `Errors` / `Samples` /
  success-only aggregates (`TPOT`, `TPS`, `Tokens`, `InputTokens`,
  `CachedTokens`, `AvgContentBytes`, `AvgChunks`) are unchanged.
- New `BenchmarkReport` fields:
  - `Started, Finished time.Time` (run wall clock, set by `RunBenchmark` /
    `RunRate`);
  - `ValidTTFB, ValidTTFT, ValidTotal int` — number of non-zero observations
    collected (denominator is `TotalRequests`);
  - `SlowTTFT5s, SlowTTFT10s, SlowTTFT20s int` — count of valid TTFT
    observations strictly greater than 5s / 10s / 20s (denominators:
    `ValidTTFT` and `TotalRequests`);
  - `AssertionChecked, AssertionPassed int` — count of samples with
    `Asserted` true and with `AssertOK` true.
- No synthetic timing is invented for requests that failed before any
  response arrived: their TTFB/TTFT/Total stay missing (`Valid*` counts show
  it).
- Pre-response failures still count in `Failed`, `Errors`, `TotalRequests`.

Text report (`FormatBenchmarkReport`), inserted after the `Total:` line and
before any throughput lines:

```
    Valid: TTFB 20/20  TTFT 20/20  Total 20/20
    Slow: >5s 0/20 (all 20)  >10s 0/20 (all 20)  >20s 0/20 (all 20)
    Assertion: 20/20
```

- `Valid:` — always printed. Streamed runs list TTFB/TTFT/Total; non-streamed
  runs list only `Total N/M`. Counts are `valid/total_requests`.
- `Slow:` — printed only for streamed runs; each entry is
  `>Ns count/validTTFT (all totalRequests)`.
- `Assertion:` — printed only when `AssertionChecked > 0`, as
  `passed/checked`.

JSON additions (`BenchmarkJSONReport`):

```json
"scenario": "short",
"started_at": "2026-12-17T15:00:00.123456Z",
"finished_at": "2026-12-17T15:00:31.987654Z",
"fresh_connection": true,
"valid": {"ttfb": 20, "ttft": 20, "total": 20},
"slow": {"gt_5s": 0, "gt_10s": 0, "gt_20s": 0},
"assertion": {"checked": 20, "passed": 20}
```

- `started_at` / `finished_at`: RFC3339Nano UTC; omitted when the report has
  no timestamps (e.g. hand-built reports in tests).
- `scenario`: scenario name; omitted for non-scenario runs (`prompt` keeps
  its existing meaning and is the scenario name for scenario runs).
- `fresh_connection`: `true` only when the flag was set.
- `valid`: always set by `JSON()`; `ttfb`/`ttft` omitted when not streamed.
- `slow`: set only when streamed.
- `assertion`: set only when `checked > 0`.

Per-request `RequestJSON` additions:

```json
"started_at": "2026-12-17T15:00:00.123456Z",
"answer_ok": true
```

- `started_at`: RFC3339Nano UTC from `Metrics.Started` (omitted when zero).
- `answer_ok`: set only when the sample was asserted; `false` for a failed
  or wrong answer.

Exit code: `runBenchmark` returns 1 when `rep.Failed > 0` **or**
`rep.AssertionChecked > rep.AssertionPassed`. Exit 2 stays config/argument
errors.

### 4. `latency --scenario` CLI wiring (`internal/cmd/benchmark.go`)

- New flag on `latency` only: `--scenario string` (default empty = off).
  Values: `short`, `long-input`, `long-output`, `all`.
  Unknown value → exit 2 with a message naming the valid values.
- Conflicts → exit 2:
  `--scenario` with `--input-tokens > 0`, with `--prompt-salt`, or with rate
  mode (`--rps` / `--duration`). `--no-stream` is allowed (assertion and
  `Total` still work; TTFB/TTFT omitted as today).
- Scenario defaults: when `--scenario` is set and `--iterations` was not
  explicitly passed, use 20; when `--concurrency` was not explicitly passed,
  use 1 (serial). Explicitly passed values win. `--max-output-tokens`
  default stays 4096 (answers are small; the cap does not bind).
- Scenario mode does not change `--reasoning-effort`: it stays at its
  current default (provider default) unless the user passes a value. Pass
  `--reasoning-effort none` to reproduce the reference package's
  thinking-disabled configuration; with §6 it now applies to all three
  formats. This keeps scenario payloads generic for models/providers that
  reject the field.
- Command timeout: the wave-mode context deadline is computed from the total
  number of wave requests across every selected (format, model, scenario)
  run — `formats × models × scenarios × iterations × concurrency × 120s`,
  with the existing 10-minute floor (`scenarios` counts 1 for non-scenario
  runs). This replaces the single-run formula, which truncated multi-format
  and multi-scenario runs. Rate mode keeps its existing duration-based
  timeout.
- Per-run prompt source: a fresh counter per (format, model, scenario) run;
  request `k` gets index `n = k` for `Scenario.Prompt(n)` and a check closure
  binding the same `n` (`Scenario.Check(n, content)`). Concurrent requests
  take distinct indices (atomic counter).
- Execution order and output: keep formats → models order, add an inner
  scenario loop, so each (format, model, scenario) prints its own header and
  report and appends one JSON report. In scenario mode the header is:

  ```
  base_url: <url>  model: <model>
  scenario=<name>  iterations=<n>  concurrency=<c>
  ```

  (append `  fresh_connection=true` when the flag is set). Non-scenario
  headers stay `iterations=…  concurrency=…  prompt=…` (same suffix rule).
- `Prompt` label: scenario name; JSON `scenario` set to the scenario name.
- The `-o` JSON report stays a flat array of `BenchmarkJSONReport`, one per
  (format, model, scenario) in execution order.

### 5. `--fresh-connection` (both `latency` and `throughput`)

- New flag in `addBenchmarkFlags`: `--fresh-connection` bool (default false).
- `registry.Params.FreshConnection bool`; format `Benchmark` constructors,
  when set, install an HTTP transport that does not reuse connections
  (`http.DefaultTransport` clone with `DisableKeepAlives: true`; disable
  HTTP/2 multiplexing too if needed so a request really opens a new
  connection). Default runs keep the current keep-alive behavior.
- JSON report sets `fresh_connection: true`; text header appends
  `fresh_connection=true`.

### 6. Messages reasoning off

- `messages.BenchmarkCase` gains `reasoningEffort string` (from
  `Params.ReasoningEffort`). In `Run`, when the value is `"none"`, set
  `Request.Thinking = &Thinking{Type: "disabled"}`. Other values are ignored
  for messages (no effort→budget mapping).
- `--reasoning-effort` help text mentions the messages mapping.
- Chat keeps `reasoning_effort`; responses keeps `reasoning.effort`.

### 7. Content-only TTFT (chat stream alignment)

`chat/stream.go`:

- `delta.ReasoningContent` is still appended to `res.ReasoningContent` (tool
  closure history depends on it) but no longer drives TTFT, `TPOTs`,
  `prevChunk`, `Chunks` or `ContentBytes`.
- Only non-empty `delta.Content` sets TTFT / TPOT gaps / chunks / bytes —
  identical to responses (`output_text.delta`) and messages (`text_delta`).
- `Metrics.ReasoningTokens` (from usage) and `res.ReasoningContent` are
  unchanged; `RequestJSON.TPOTMS` keeps its existing formula
  `(total - ttft) / completion_tokens`.

### 8. Documentation

- `README.md`: latency scenario table and examples (`--scenario all`),
  `--fresh-connection`, new flags, output example with `Valid:` / `Slow:` /
  `Assertion:`, TTFT content-only definition, connection-reuse note.
- `docs/design.md`: benchmark flags, metrics definitions, scenario mode,
  JSON schema additions.
- `.claude/skills/llm-api-test/SKILL.md`: latency command examples, cost
  note (scenario run ≈ 20 requests per scenario per format), reading-results
  guidance (TTFT excludes reasoning; failed requests stay in denominators;
  slow thresholds), differences from the reference package (keep-alive reuse
  by default, nearest-rank percentiles).

### 9. Verification

- `internal/cases`: scenario table (names/order, per-`n` prompt variation,
  correct answers pass, wrong/markdown-fenced long-output fails).
- `internal/runner`: aggregate includes failed samples' partial timings,
  valid counts, slow thresholds at 5/10/20s, assertion counts, content
  cleared after check; JSON fields (`valid`, `slow`, `assertion`,
  `started_at`/`finished_at`, `answer_ok`); text lines.
- `internal/chat`: reasoning deltas no longer set TTFT/TPOTs/Chunks/bytes but
  still populate `ReasoningContent`/`ReasoningTokens`; partial metrics survive
  a mid-stream failure.
- `internal/responses`, `internal/messages`: partial metrics survive a
  mid-stream failure; messages `reasoning-effort none` sends
  `thinking: {"type":"disabled"}`.
- `internal/cmd`: scenario end-to-end against a mock that answers the
  scenario prompts (correct and wrong answers), default 20×1 serial, flag
  overrides, `--scenario all` × `--api-format all` report count, conflict
  and unknown-scenario exit 2, assertion failure exit 1, `--fresh-connection`
  report field and per-request new connections (server connection count).
- `make verify` and `go test -count=1 ./...` green before code commits.

## Calls made by the designer (check these while reading)

1. **Scope**: full alignment (A) — scenarios + assertions + failure-aware
   stats + controls. Existing `latency`/`throughput` defaults otherwise
   unchanged.
2. **Self-written prompts**: equivalent workload shapes, not copied strings;
   sample index `n` varies the task (operands / sample id) to avoid identical
   prompts; long-input keeps a fixed 180-line prefix (same caching profile as
   the reference), short and long-output vary from the start.
3. **Scenario defaults**: 20 iterations × 1 concurrency per scenario (3×20 =
   60 requests per format, 180 across three formats), explicit flags win.
4. **Scenario conflicts**: `--input-tokens`, `--prompt-salt`, rate mode exit
   2; `--no-stream` allowed.
5. **Assertion semantics**: exact trimmed integer match for short/long-input;
   semantic JSON array match for long-output. Failed requests count as
   checked-but-not-passed. Wrong-answer samples still contribute their
   timing observations. Assertion failure makes the command exit 1.
6. **Failure accounting**: timings collected from all samples that observed
   them (failed mid-stream included); token/throughput aggregates stay
   success-only; no synthetic Total for pre-response failures.
7. **Slow thresholds** are TTFT-only (>5s/>10s/>20s), matching the reference
   package's slow-request column; denominators are valid TTFT and
   total_requests.
8. **Percentiles unchanged** (nearest-rank); no linear interpolation.
9. **Windows not added** to reports; derivable from per-request `started_at`
   and serial order.
10. **UTC timestamps** go in JSON only (report `started_at`/`finished_at`,
    per-request `started_at`); text report has no timestamp line.
11. **Assertion check runs in the runner** using `Metrics.Content` (cleared
    afterwards); `BenchmarkCase.Run` keeps its `(ctx, model, prompt string)`
    signature, only exposes `res.Content`, and preserves partial
    `res.Metrics` on error; `promptOf` becomes
    `func() registry.BenchmarkPrompt`.
12. **TTFT = first content delta on all protocols**; chat excludes
    `reasoning_content` from TTFT/TPOTs/Chunks/ContentBytes, keeps
    `ReasoningContent` and `ReasoningTokens`; `RequestJSON.TPOTMS` formula
    unchanged.
13. **`--fresh-connection`** opt-in on both benchmark commands; default
    keep-alive unchanged; transport disables keep-alive (and HTTP/2
    multiplexing if needed so one request = one connection); recorded in
    report.
14. **Messages thinking off** only for `--reasoning-effort none`
    (`thinking: {"type":"disabled"}`); other values ignored.
15. **Reports for scenario runs** keep `case_id` `<format>:benchmark`,
    `mode` `latency`; `prompt` and `scenario` both carry the scenario name;
    JSON report order is format → model → scenario.
16. **Thinking stays opt-in in scenario mode**: `--scenario` does not
    auto-set `--reasoning-effort none`; docs/skill instruct passing it to
    match the reference methodology. Avoids breaking providers/models that
    reject `reasoning_effort`/`thinking` on every scenario request.
17. **Wave-mode timeout scales with total requests** across formats ×
    models × scenarios (120s/request, 10m floor); rate-mode timeout
    unchanged.

## Open items left to the builder

- Where the fresh-connection transport helper lives (`internal/httpx` or
  each format, like `soakHTTPClient`), and the exact way HTTP/2 multiplexing
  is prevented so a connection-count test is deterministic.
- Exact wording of invalid-scenario and conflicting-flag error messages
  (must name the offending flag/value).
- Exact scenario header line whitespace and the helpers for the scenario
  prompt counter/check closure.
- How the cmd mock server answers scenario prompts in all three formats
  (extract the prompt text from the request body and answer the arithmetic /
  return the 1..100 array, plus a wrong-answer switch for the failure test).
- Whether messages should warn for non-`none` `--reasoning-effort` values
  (design: ignore silently).
- Placement of new `BenchmarkReport` fields and JSON struct helpers.
