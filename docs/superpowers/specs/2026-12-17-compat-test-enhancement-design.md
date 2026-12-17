# Compatibility test enhancement — design

Date: 2026-12-17
Status: draft, pending approval

## Intent

`llm-api-test compatibility` is the tool cuberouter uses to gate a supplier
channel: run the same cases against the channel and (separately) against the
baseline, then diff the `-o` JSON reports in the skill. Today the compatibility
check only answers "did the endpoint return something usable": 17 cases, a
`Pass bool` result, four JSON fields, no negative tests, no tool round trip,
no request evidence.

This round upgrades the compatibility test itself to the "consistency and
functional acceptance" level:

1. Verdict model: `PASS` / `FAIL` / `INCONCLUSIVE` / `NOT_RUN` plus a case
   intent (`positive` / `negative` / `probe`).
2. Negative and error-contract cases: invalid/missing auth, missing required
   fields, invalid parameter value -> assert the request is rejected (4xx +
   error object).
3. Tool closure: assert the tool call's arguments, send the tool result back
   using the tool call ID returned by that same response, and assert the final
   answer.
4. Stream terminal / usage consistency assertions, and per-case machine
   readable evidence (request, response, HTTP status, usage, timing) in the
   `-o` JSON report.

## Goals

- Every compatibility result carries a four-state verdict and a declared
  intent; the text report and the JSON report both show them.
- Negative cases per format: a 4xx with an error object is `PASS` (expected
  rejection); a 2xx is `FAIL`; a 5xx is `FAIL`; a transport error without an
  HTTP response is `INCONCLUSIVE`.
- Each tool case per format proves a full round trip: call with expected
  arguments -> tool result keyed by the real returned call ID -> final answer
  equals the receipt. Streamed tool-call fragments are assembled correctly.
- One `stream-usage` case per format asserts the protocol completion marker and
  usage presence/consistency.
- Every case records its exchanges in the JSON report: request body, HTTP
  status, finish/terminal marker, raw usage, usage issues, error object, and
  timing (TTFB/TTFT/total).
- Existing stable case IDs stay unchanged; existing positive assertions stay
  as they are; `--api-format`, case selection, `--no-stream`, and basic-case
  gating keep working.

## Non-goals

- Baseline diff inside the tool. Baseline comparison stays a skill workflow:
  run both configs, keep both `-o` JSONs, diff them in the report.
- Parameter/capability matrix (thinking levels, temperature/top_p boundaries,
  stop lists, logprobs, strict JSON schemas, vision). That is the next round.
- Model-specific assertions. Nothing in these generic cases may depend on
  DeepSeek-V4.1-Flash-only fields (`thinking`, `reasoning_effort` mapping,
  `prefix`, `mcp_servers`, ...).
- Budget guard, redaction, evidence ZIP packaging, 401/402/429 circuit breaker.
- Changing benchmark / cache / soak behavior.

## Anti-goals

- Do not call "parameter accepted" a capability PASS when semantics were not
  verified; such cases are `probe` intent and end in `INCONCLUSIVE`.
- Do not assert provider-specific error codes or messages in negative cases;
  only "rejected (4xx) and an error object is present". Record the actual
  `error.type` / `error.code` in evidence for later baseline diff.
- Do not create a second code path for "compat v2".

## Current state (what the change touches)

- `internal/registry/registry.go`: `CompatResult{Pass bool, Detail, Raw}`;
  `CompatCase` has no intent.
- `internal/runner/runner.go`: `RunCompat` skips the remaining cases when the
  first case is not pass, writing `Pass:false`, detail `skipped: basic
  failed`; `AnyFailed` is any `!Pass`.
- `internal/runner/json.go`: `CompatJSONCase{ID, Name, Support, Detail}`,
  `CompatJSONReport{..., Support}`; `BuildCompatJSON`.
- `internal/cmd/compatibility.go`: text lines `PASS`/`FAIL`; exit code.
- Format clients:
  - `internal/chat/{client,stream}.go`, `internal/responses/{client,stream}.go`,
    `internal/messages/{client,stream}.go`: `Send` returns `*Result` or a
    plain `fmt.Errorf("HTTP %d: ...")` on non-2xx, so the status and error body
    are lost; auth header is fixed from config; no way to send a request with
    invalid or missing auth.
  - chat stream appends `delta.tool_calls` without merging by `index`, so
    fragmented tool arguments break; responses stream keeps function calls
    from `output_item.done` but drops `call_id`; messages stream drops
    `tool_use` id and overwrites usage on `message_delta`; none of the clients
    record finish/terminal markers; chat compat stream does not request
    `stream_options.include_usage`.
- Tests: `internal/{chat,responses,messages}/cases_test.go`,
  `internal/runner/metrics_test.go` (fake `CompatCase`s),
  `internal/cmd/cmd_test.go` (mock handler + `allCaseIDs`).
- Docs: `README.md` compatibility table, `docs/design.md` test organization,
  `.claude/skills/llm-api-test/SKILL.md` case count / JSON schema notes.

## Approaches

**A. Extend in place (chosen).** Add verdict/intent and a shared
`registry.Exchange` evidence type; each format client fills the exchange on
every response (including non-2xx); new cases live in the format packages;
per-format small helpers attach evidence. Pros: matches the existing
architecture (format packages own wire specifics, registry owns shared
types), no new CLI surface, incremental and directly testable in each package.
Cons: touches all three format packages and their tests.

**B. Data-driven case library** (like the DeepSeek package's `cases.json`).
JSON case definitions plus a generic runner. Pros: adding cases is data-only.
Cons: tool closure needs dynamic IDs and protocol-shaped follow-up requests
that static JSON cannot express; loses typed Go assertions; large rewrite for
35 cases. Rejected.

**C. A separate `compat` v2 command with built-in baseline diff.** Pros:
clean start, could embed compare. Cons: duplicates clients/runner; baseline
diff is explicitly deferred to the skill; new surface without need. Rejected.

## Design

### 1. Verdicts and intents

In `internal/registry`:

```go
type CompatVerdict string

const (
    VerdictPass         CompatVerdict = "PASS"
    VerdictFail         CompatVerdict = "FAIL"
    VerdictInconclusive CompatVerdict = "INCONCLUSIVE"
    VerdictNotRun       CompatVerdict = "NOT_RUN"
)

type CompatIntent string

const (
    IntentPositive CompatIntent = "positive"
    IntentNegative CompatIntent = "negative"
    IntentProbe    CompatIntent = "probe"
)
```

- `CompatResult` becomes `{Verdict CompatVerdict; Detail string; Raw string;
  Exchanges []Exchange}`. `cases.Pass`/`cases.Fail`/`FailRaw` set the verdict;
  add `cases.Inconclusive(detail, raw)`.
- `CompatCase` gains `Intent() CompatIntent`. All 17 existing cases declare
  `IntentPositive`; negative cases declare `IntentNegative`. `probe` exists
  for future observation-only cases; none are added this round.
- Verdict rules:
  - `PASS`: the case assertion holds (for a negative case: rejected as
    expected).
  - `FAIL`: assertion violated, HTTP 5xx, 3xx, malformed 2xx (decode or shape
    error), a complete 2xx stream that closed without the completion marker
    when the case asserts the marker (`stream-usage`), or an HTTP error where
    an acceptance was expected.
  - `INCONCLUSIVE`: no capability verdict — no HTTP response was obtained
    (transport error, timeout), a read error / context deadline hit after
    HTTP 200 before the response completed, or a probe observation.
    A clean EOF without a completion marker on a generic positive case keeps
    today's behavior (content present passes; `Terminal` is recorded in
    evidence).
  - `NOT_RUN`: gated by a failed basic case, detail `skipped: basic failed`
    (also when the basic case ends `INCONCLUSIVE`).
- Runner gating keeps the current contract: the first case of a format is
  `basic`; if its verdict is not `PASS`, all following cases get
  `VerdictNotRun`.
- Exit code and report `support` come from one rule, unchanged from today:
  `support` is true iff every case verdict is `PASS`; `AnyFailed` (exit 1) is
  true whenever any case verdict is not `PASS`. A non-basic `INCONCLUSIVE`
  therefore still exits 1 and makes the format unsupported — the gate stays
  strict until probe cases exist, and probe cases will need their own rule.
- Text output prints `<id padded> <VERDICT>  <detail>`.

### 2. Exchange evidence (used by every case)

In `internal/registry`:

```go
type TimingMS struct {
    TTFBMS  int64 `json:"ttfb_ms,omitempty"`
    TTFTMS  int64 `json:"ttft_ms,omitempty"`
    TotalMS int64 `json:"total_ms"`
}

// Exchange is the machine-readable record of one HTTP request/response
// exchange made by a compatibility case.
type Exchange struct {
    Request     json.RawMessage `json:"request,omitempty"`
    HTTPStatus  int             `json:"http_status"`
    Finish      string          `json:"finish,omitempty"`   // finish_reason / status / stop_reason
    Terminal    string          `json:"terminal,omitempty"` // completion marker observed, "" when missing
    Usage       json.RawMessage `json:"usage,omitempty"`    // raw usage object
    UsageIssues []string        `json:"usage_issues,omitempty"`
    Error       json.RawMessage `json:"error,omitempty"`    // provider error object, when present
    TimingMS    TimingMS        `json:"timing_ms"`
    Raw         string          `json:"raw,omitempty"`      // response body or concatenated SSE data
}
```

- Each format `Result` embeds (or carries) the exchange and fills it inside
  `sendPlain` / `sendStream`: request bytes, HTTP status, finish/terminal,
  raw usage, error object, timing, raw body. Transport failures still produce
  an exchange with `HTTPStatus: 0` and timing, so cases can attach it.
- SSE completion markers per protocol:
  - chat: `DONE` (`[DONE]` sentinel) or `finish_reason` (non-empty
    `finish_reason` chunk) — same definition as `chat/soak.go`.
  - responses: `response.completed`.
  - messages: `message_stop`.
  - non-streamed requests: terminal is derived from a non-empty
    `finish_reason` / response `status` / `stop_reason`; recorded as the
    protocol's finish marker.
- Usage issues are protocol-specific, computed from the raw usage object
  (presence in the raw JSON, not zero values):
  - chat: `prompt_tokens`, `completion_tokens`, `total_tokens` present and
    non-negative ints; `prompt_tokens + completion_tokens == total_tokens`.
  - responses: `input_tokens`, `output_tokens` present and non-negative.
  - messages: `input_tokens`, `output_tokens` present and non-negative; cache
    token fields, when present, non-negative.
  - Usage absent on a 2xx response is one issue: `usage missing`.
  - Fix `messages` stream usage: merge `message_start` usage with
    `message_delta` usage instead of replacing (preserve `input_tokens` and
    cache fields).
- Chat streamed requests: the compatibility client adds
  `stream_options: {include_usage: true}` automatically when streamed (and
  omits it when `--no-stream`), matching the benchmark, so usage evidence is
  available on every streamed chat response.
- Field `Error` holds the response's top-level `error` object when the body
  is JSON with one (also for in-band stream error events). On non-2xx the
  client still returns an `error` to callers, but now the `Result` is non-nil
  so cases can inspect status and error and attach the exchange.

### 3. Negative cases (per format, intent `negative`)

Each format adds the same five cases. Bodies are built as raw JSON so fields
can be omitted or given wrong values. Clients gain a raw-body send path with
an auth mode (below); negative requests are non-streamed.

| case | request | expected |
|---|---|---|
| `auth-invalid` | normal tiny request, wrong credential (`invalid-test-credential`) | 4xx + error object |
| `auth-missing` | normal tiny request, auth header omitted | 4xx + error object |
| `missing-model` | body without `model` | 4xx + error object |
| `missing-required` | body without the protocol's primary input (`messages` for chat/messages; `input` and `instructions` both omitted for responses) | 4xx + error object |
| `invalid-param` | body with negative output budget (`max_completion_tokens: -1` chat, `max_output_tokens: -1` responses, `max_tokens: -1` messages) | 4xx + error object |

Auth header mapping: chat/responses `Authorization: Bearer <key>`; messages
`x-api-key: <key>`.

Judging (shared helper, protocol-agnostic over `Exchange`):

- 4xx except 408/429, with a valid error member -> `PASS` ("rejected as
  expected (HTTP <n>, error present)").
- 4xx with no error member (non-JSON body, or JSON without a top-level
  `error`) -> `FAIL` ("rejected without error object").
- 2xx -> `FAIL` ("expected rejection, got HTTP <n>").
- 3xx or 5xx -> `FAIL` ("expected 4xx rejection, got HTTP <n>").
- 408 / 429 -> `INCONCLUSIVE` (timeout / throttled; rejection not verified).
- no HTTP response (transport/timeout) -> `INCONCLUSIVE` ("did not complete:
  ...").
- "Valid error member" = response body is a JSON object with a top-level
  `error` whose value is non-null and non-empty (a non-empty object, or a
  non-empty string). The `error` member is recorded raw in `Exchange.Error`
  for later baseline diff; exact `error.type` / `error.code` are not
  asserted.
- Evidence records the actual status and error body for later baseline diff.

This needs clients to support sending with `AuthDefault`, `AuthMissing`, or
`AuthInvalid`:

```go
// registry
type AuthMode int

const (
    AuthDefault AuthMode = iota
    AuthMissing
    AuthInvalid
)
```

Normal `Send` keeps using `AuthDefault`; `SendRaw(ctx, body, auth)` posts a
pre-encoded body with the selected auth mode.

### 4. Tool closure (enhance the existing tool cases)

`chat:tool-call`, `responses:tool-call`, `messages:tool-use` keep their IDs
and become a two-exchange round trip:

1. Send the existing tool definition with a prompt that asks for one call with
   fixed arguments, e.g. `get_weather({"location":"Shanghai"})`, and says to
   reply with exactly the receipt text after the tool result.
2. Assert: exactly one tool call; name `get_weather`; arguments parse as a
   JSON object with `location == "Shanghai"`; the call ID is non-empty.
3. Closure request: echo the assistant turn protocol-natively and append the
   tool result `RCPT_91` keyed by the real returned ID; `tool_choice` `none`
   where the protocol has it:
   - chat: assistant message with `tool_calls` (and `reasoning_content` when
     the response carried one — required by thinking-mode providers), then a
     `tool` message with `tool_call_id`.
   - responses: input item list containing the original user item, the
     response's output items (function_call with its `call_id`), and
     `function_call_output` with `call_id` + `RCPT_91`; `tool_choice: "none"`.
   - messages: assistant content blocks (tool_use with id/name/input; keep
     thinking blocks with signature when present), then a user message with a
     `tool_result` block with `tool_use_id` + `RCPT_91`; `tool_choice:
     {"type": "none"}`.
4. Assert the second response's text is `RCPT_91` (trimmed). Evidence holds
   both exchanges. A failure in phase 1 does not send phase 2.

Supporting fixes this requires:

- chat stream: merge `delta.tool_calls` by `index` (accumulate id/type/name/
  arguments) instead of appending chunks; capture `reasoning_content` and
  the raw assistant message pieces needed for the closure.
- chat request structs: `Message` needs `tool_calls`, `tool_call_id`, and
  `reasoning_content`; `Request` needs `tool_choice`.
- responses: `ToolCall` needs `call_id`; keep the response's output items for
  replay; `Request.Input` accepts a string or an item list (`any`), and
  `tool_choice` is available.
- messages: `ToolCall` needs `id` (stream parser currently drops it); keep the
  assistant response blocks for replay; `Message.Content` accepts a string or
  content-block list (`any`); `Request` needs `tool_choice`.
- Determinism helper: existing exact-match cases set `temperature: 0` and
  retry once without it when the provider rejects temperature
  (`cases.TemperatureRejected`). Tool cases may do the same for the closure
  request if needed; keep whatever is already used for exact-match cases.

### 5. `stream-usage` case (per format, intent `positive`)

One new case per format: a tiny streamed request ("reply with pong") with
`stream_options.include_usage` for chat (when streaming). Assertions:

- HTTP 200 and no client error.
- Terminal marker observed per protocol (chat: `DONE` or `finish_reason`;
  responses: `response.completed`; messages: `message_stop`).
- `usage_issues` empty (usage present + protocol consistency rules above).
- With `--no-stream`: terminal is the non-empty finish/status/stop_reason and
  usage comes from the body; the case still runs.

Detail names the first failing point; evidence carries the exchange.

### 6. JSON report

`CompatJSONCase` becomes:

```go
type CompatJSONCase struct {
    ID       string              `json:"id"`
    Name     string              `json:"name"`
    Intent   string              `json:"intent"`
    Verdict  string              `json:"verdict"`
    Support  bool                `json:"support"` // kept for existing consumers: verdict == PASS
    Detail   string              `json:"detail,omitempty"`
    Evidence []registry.Exchange `json:"evidence,omitempty"`
}
```

`CompatJSONReport.Support` stays "every case PASS". The skill's compatibility
template states map 1:1: `PASS` -> P, `FAIL` -> F, `INCONCLUSIVE` -> U (did
not complete / inconclusive, not a capability verdict), `NOT_RUN` -> N.

### 7. Documentation and tests

- Update `README.md` compatibility case table (17 -> 35: chat 11, responses
  13, messages 11), JSON report description, exit-code note.
- Update `docs/design.md` test organization and verdict/exit rules.
- Update `.claude/skills/llm-api-test/SKILL.md` case count and JSON schema
  notes; adjust the template's U legend wording if needed (no restyling).
- Tests per format package: each new case pass/fail path, demo transport
  failure -> INCONCLUSIVE, tool closure with fragmented stream chunks and
  second-request shape, stream-usage terminal/usage failures, auth modes,
  raw-body send. Update `apiMockHandler` in `internal/cmd/cmd_test.go` to
  answer negative and closure requests, extend `allCaseIDs`, assert intents,
  verdicts, NOT_RUN rows, evidence presence in JSON, exit-code semantics.
  Update fake `CompatCase` implementations in `internal/runner/metrics_test.go`.

## Calls made by the designer (check these while reading)

1. Verdict semantics: no HTTP response / transport / timeout / post-200 read
   error -> `INCONCLUSIVE`; HTTP error for a positive case, malformed 2xx,
   and a clean stream closing without its marker where asserted -> `FAIL`.
2. Exit code: strict — 0 iff every case is `PASS`; report `support` uses the
   same rule. A non-basic `INCONCLUSIVE` exits 1 today; probe cases will get
   their own rule when they exist.
3. Negative rejection check: 4xx except 408/429 + a valid top-level `error`
   member -> PASS; 4xx without error member -> FAIL; 408/429 -> INCONCLUSIVE;
   2xx/3xx/5xx -> FAIL. Exact type/code/param are recorded, not asserted.
4. Negative case set is five per format (auth invalid/missing, missing model,
   missing primary required field, negative output budget).
5. `stream-usage` is a dedicated case per format rather than failing every
   case when usage/terminal is missing.
6. Chat compatibility streamed requests always request
   `stream_options.include_usage`; messages stream usage merges
   `message_start` + `message_delta`.
7. Tool closure echoes the assistant turn protocol-natively (including
   reasoning/thinking history when present) so thinking-mode providers accept
   the second request.
8. JSON keeps `support` (true iff PASS) alongside the new `verdict`, for
   existing consumers; evidence is an array of exchanges on each case.

## Open items left to the builder

- Exact struct shapes in each format package and helper names.
- Error-object extraction details on stream error events.
- Whether `list` output should show intent (optional).
- Raw-response size cap in evidence (none planned; compat responses are small).
