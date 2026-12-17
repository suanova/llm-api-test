# Compatibility probe matrix + baseline profile — design

Date: 2026-12-17
Status: draft, pending approval
Builds on: PR #25 (`be993f4`) — verdict/intent/exchange model, negative cases,
tool closure, stream-usage, 35 compatibility cases.

## Intent

Add baseline-derived parameter verification to `llm-api-test compatibility`.
The 35 existing cases assert the protocol shape and error contract. This round
adds the first slice of the "parameter / capability matrix" (item 5):
sampling and parameter boundaries — `temperature`, `top_p`, `stop`, `logprobs`
and zero output budget — across chat, responses and messages.

Model-specific constraints (which parameter ranges are accepted, which effort
levels exist, whether a model supports vision) are not universal across
OpenAI/Anthropic-compatible providers, so the matrix does not hard-code
expectations. Instead:

- A `profile` subcommand runs a fixed probe suite against a baseline and
  writes a **profile snapshot** (reviewed-gated YAML).
- `compatibility --profile <file>` runs the same probes against a supplier and
  judges them against the snapshot (`PASS` / `FAIL`).
- Without a profile, probe cases are observation-only (`intent: probe`,
  verdict `INCONCLUSIVE` + evidence) and are opt-in (selected explicitly);
  the default compatibility run stays the 35 existing cases.

This is A (profile-gated assertions, but generated from baseline rather than
hand-written) + C (probe observation + skill-side baseline diff) with the
existing negative cases as B.

## Goals

- A `profile` YAML format (version 1) holding the model id, source, generation
  timestamp, human `reviewed` gate, and per-probe observations
  (`outcome: accepted|rejected`, `http_status`, optional `error_type` /
  `error_code`, optional `facts`).
- `llm-api-test profile -c <config> -o <profile.yaml>`: runs the probe suite
  against the configured baseline (exactly one model), writes the profile
  with `reviewed` empty. Refuses to overwrite an existing file unless
  `--force`. Aborts without writing when any probe is inconclusive or
  unexpected (transport/timeout/5xx/malformed 2xx).
- 31 probe cases (chat 13, responses 8, messages 10) with stable IDs and
  `intent: probe`, non-streamed raw JSON requests, evidence recorded in the
  existing `Exchange` (plus a `facts` map on `Exchange` for response facts
  such as logprobs presence).
- `compatibility --profile <file>`:
  - rejects an unreviewed profile (empty `reviewed`) with exit 2;
  - includes the probe cases and judges each against the profile;
  - `PASS` when outcome (accepted/rejected) and recorded facts match the
    profile; `FAIL` on mismatch or unexpected HTTP outcome; `INCONCLUSIVE` on
    transport/timeout/408/429; `NOT_RUN` (`probe not in profile`) when the
    profile has no entry for the probe.
- Without `--profile`: default compatibility runs the 35 existing cases
  unchanged; probe cases run only when explicitly selected (by exact
  `format:probe-...` id, bare `probe-...` name, or `--profile`), and then
  always return `INCONCLUSIVE` with the observed outcome in the detail and
  evidence.
- Exit code rule unchanged: 0 iff every executed case is `PASS`.
- JSON report gains optional profile metadata (model/source/generated/
  reviewed); case schema unchanged otherwise.
- README, `docs/design.md` and the llm-api-test skill document the profile
  flow, the probe table and the `--profile` flag.

## Non-goals

- thinking / effort levels, structured-output strict types, vision/media,
  protocol compatibility fields (`mcp_servers`, `container`, ...), multi-turn
  and system-instruction matrix, tool-schema negatives.
- In-tool baseline diff; comparing two `-o` JSONs stays a skill workflow.
- Absolute (profile-free) PASS/FAIL assertions for range probes; only the
  existing negative cases make absolute assertions.
- Streaming probe requests (stream contract is covered by `stream-usage`).
- Hand-authored profiles as the primary path (a generated profile can be
  edited by hand before setting `reviewed`, but no hand-written contract is
  required).

## Anti-goals

- Do not let a probe claim capability without a reviewed profile: without a
  profile a probe never returns `PASS` or `FAIL`.
- Do not change the 35 existing cases, their IDs, assertions, or the default
  compatibility run.
- Do not bake any model/vendor-specific range into case code; every range
  expectation comes from the profile.

## Current state (post PR #25)

- `internal/registry`: `CompatVerdict` (PASS/FAIL/INCONCLUSIVE/NOT_RUN),
  `CompatIntent` (positive/negative/probe), `CompatResult{Verdict, Detail,
  Raw, Exchanges}`, `Exchange` (request, HTTP status, finish, terminal,
  usage + usage_issues, error, err, incomplete, timing, raw), `AuthMode`,
  `Params{Config, Stream, Debug, MaxOutputTokens, ReasoningEffort}`.
- `internal/cases/compat.go`: `PassEx`, `FailEx`, `JudgeRejection`,
  `ValidErrorMember`, `CheckToolArgs`, `ToolClosurePrompt`, `ToolReceipt`.
- Format clients (`chat`, `responses`, `messages`) expose `SendRaw(ctx, body,
  auth)` non-streamed raw JSON with full `Exchange` evidence.
- `internal/cmd/compatibility.go`: `compatibility [tests...]` with
  `--api-format`, `selectTests` rules (no args = all, `format:id`, bare name,
  format name), text output `<id padded> <VERDICT> <detail>`, JSON report via
  `runner.BuildCompatJSON`, strict exit code (`runner.AnyFailed` = any
  verdict != PASS).
- `internal/config`: YAML config (`base_url`, `models`, `api_key`); `yaml.v3`
  already a dependency.
- Tests: per-format `httptest` suites, `internal/cmd/cmd_test.go` mock +
  `--no-stream` e2e, `internal/runner` JSON tests.

## Approaches

**A. Hand-authored per-model contract profiles.** Full control over expected
ranges/levels, but every model and version needs manual upkeep and drifts from
the vendor docs. Rejected as the primary path.

**B. Baseline-generated profile snapshot + fixed probe suite (chosen).**
Probe candidates are a fixed protocol-level list; running them against the
baseline records accept/reject + facts as the contract snapshot. Supplier
runs assert against the snapshot. Maintenance is "regenerate when the model
version changes + human review". Matches the existing baseline-as-anchor
acceptance model and needs no new expectation language.

**C. Absolute protocol-level assertions for every probe.** Rejected for range
probes because acceptance varies by model/provider (e.g. some models reject
temperature outright) — would false-fail valid models. Existing negative
cases remain the absolute layer; type-error probes are explicitly deferred.

**D. Probe-only observations everywhere + skill diff only.** No `PASS/FAIL`
without a baseline run. Simpler, but loses single-run supplier self-test
verdicts and the readable contract artifact. The chosen approach keeps this
as the no-profile mode.

## Design

### 1. Profile format and package

New package `internal/profile` (YAML via the existing `gopkg.in/yaml.v3`,
no new dependency):

```go
const Version = 1

type Profile struct {
    Version    int                         `yaml:"version"`
    Model      string                      `yaml:"model"`
    Source     string                      `yaml:"source"`     // "baseline-snapshot"
    Generated  string                      `yaml:"generated"`  // RFC3339 UTC
    Reviewed   string                      `yaml:"reviewed,omitempty"`
    ReviewNote string                      `yaml:"review_note,omitempty"`
    Probes     map[string]ProbeObservation `yaml:"probes"`
}

type ProbeObservation struct {
    Outcome    string            `yaml:"outcome"`              // accepted | rejected
    HTTPStatus int               `yaml:"http_status"`
    ErrorType  string            `yaml:"error_type,omitempty"`
    ErrorCode  string            `yaml:"error_code,omitempty"`
    Facts      map[string]string `yaml:"facts,omitempty"`
}

func Load(path string) (*Profile, error)  // validates version == 1, probes non-empty
func Save(path string, p *Profile) error
func (p *Profile) IsReviewed() bool      // Reviewed != ""
```

Example:

```yaml
version: 1
model: deepseek-v4.1-flash
source: baseline-snapshot
generated: 2026-12-17T08:00:00Z
reviewed: 2026-12-17
probes:
  chat:probe-temperature-2:
    outcome: accepted
    http_status: 200
  chat:probe-temperature-above:
    outcome: rejected
    http_status: 400
    error_type: invalid_request_error
  chat:probe-logprobs-20:
    outcome: accepted
    http_status: 200
    facts:
      logprobs_present: "true"
```

### 2. Outcome classification and judging

Add to `internal/cases/compat.go` (or a new `internal/cases/classify.go`) a
shared classifier; `JudgeRejection` is refactored to use it without changing
its verdicts or detail strings:

```go
// Outcome kinds returned by ClassifyExchange.
const (
    OutcomeAccepted     = "accepted"
    OutcomeRejected     = "rejected"
    OutcomeInconclusive = "inconclusive"
    OutcomeUnexpected   = "unexpected"
)

// ClassifyExchange returns the outcome kind, a human detail, and the
// provider error type/code when present.
func ClassifyExchange(ex registry.Exchange) (kind, detail, errType, errCode string)
```

Rules:
- `ex.Incomplete || ex.HTTPStatus == 0` -> `inconclusive` ("did not complete: <Err>").
- 408/429 -> `inconclusive` ("HTTP <n>; result not verified").
- 2xx with `ex.Err != ""` (decode failure) -> `unexpected` ("malformed 2xx: <Err>").
- 2xx otherwise -> `accepted` ("HTTP <n>").
- 4xx with `ValidErrorMember(ex.Error)` -> `rejected` ("HTTP <n>, error present");
  `errType`/`errCode` extracted from the error object when string fields.
- 4xx without a valid error member -> `unexpected` ("HTTP <n>, without error object").
- 3xx/5xx -> `unexpected` ("HTTP <n>").

Add `Facts map[string]string \`json:"facts,omitempty"\`` to
`registry.Exchange`; probe cases set it before judging.

`JudgeProbe` in `internal/cases`:

```go
func JudgeProbe(p *profile.Profile, id string, ex registry.Exchange) *registry.CompatResult
```

- No profile (`p == nil`): `VerdictInconclusive`, detail `observed <classifier
  detail>` (e.g. `observed accepted (HTTP 200)`, `observed rejected (HTTP 400,
  error present)`), exchange attached. Never PASS/FAIL.
- Profile has no `id`: `VerdictNotRun`, detail `probe not in profile`.
- Profile entry exists:
  - classifier `inconclusive` -> `VerdictInconclusive` (same detail as above).
  - classifier `unexpected` -> `VerdictFail` (`profile <expected>, got <detail>`).
  - kind != expected -> `VerdictFail` (`profile accepted, got rejected (HTTP 400,
    error present)` / `profile rejected, got accepted (HTTP 200)`).
  - any `obs.Facts` key whose observed value differs -> `VerdictFail`
    (`fact <key>: profile <want>, got <got>`).
  - else `VerdictPass` (`matches profile: <outcome> (HTTP <n>)`, plus facts
    when present).

### 3. Probe suite

Each format gets `probe.go` with `probeCases(client *Client, prof *profile.Profile)
[]registry.CompatCase`, same shape as `negativeCases`. Probe cases:

- `Intent() == registry.IntentProbe`, IDs `<format>:probe-<name>`.
- Request = base JSON body (same as the negative-case base body) with the
  probe field applied, posted via `SendRaw(ctx, body, registry.AuthDefault)`.
- Set `res.Exchange.Facts` where the probe defines facts, then return
  `cases.JudgeProbe(prof, id, res.Exchange)`.
- Registered in `Format().Cases(p)` after `stream-usage`, before the negative
  cases, using `p.Profile` (new `Profile *profile.Profile` field on
  `registry.Params`).

Probe list (31 cases):

| Probe ID | Request change over base body | Facts |
|---|---|---|
| `chat:probe-temperature-0` | `temperature: 0` | |
| `chat:probe-temperature-2` | `temperature: 2` | |
| `chat:probe-temperature-below` | `temperature: -0.1` | |
| `chat:probe-temperature-above` | `temperature: 2.1` | |
| `chat:probe-top_p-0` | `top_p: 0` | |
| `chat:probe-top_p-1` | `top_p: 1` | |
| `chat:probe-top_p-above` | `top_p: 1.1` | |
| `chat:probe-stop-16` | `stop: ["stop_0", ... 16 items]` | |
| `chat:probe-stop-17` | `stop: ["stop_0", ... 17 items]` | |
| `chat:probe-logprobs-0` | `logprobs: true, top_logprobs: 0` | `logprobs_present` |
| `chat:probe-logprobs-20` | `logprobs: true, top_logprobs: 20` | `logprobs_present` |
| `chat:probe-logprobs-21` | `logprobs: true, top_logprobs: 21` | |
| `chat:probe-max-tokens-0` | `max_completion_tokens: 0` | |
| `responses:probe-temperature-0` | `temperature: 0` | |
| `responses:probe-temperature-2` | `temperature: 2` | |
| `responses:probe-temperature-below` | `temperature: -0.1` | |
| `responses:probe-temperature-above` | `temperature: 2.1` | |
| `responses:probe-top_p-0` | `top_p: 0` | |
| `responses:probe-top_p-1` | `top_p: 1` | |
| `responses:probe-top_p-above` | `top_p: 1.1` | |
| `responses:probe-max-tokens-0` | `max_output_tokens: 0` | |
| `messages:probe-temperature-0` | `temperature: 0` | |
| `messages:probe-temperature-1` | `temperature: 1` | |
| `messages:probe-temperature-below` | `temperature: -0.1` | |
| `messages:probe-temperature-above` | `temperature: 1.1` | |
| `messages:probe-top_p-0` | `top_p: 0` | |
| `messages:probe-top_p-1` | `top_p: 1` | |
| `messages:probe-top_p-above` | `top_p: 1.1` | |
| `messages:probe-stop-16` | `stop_sequences: [... 16 items]` | |
| `messages:probe-stop-17` | `stop_sequences: [... 17 items]` | |
| `messages:probe-max-tokens-0` | `max_tokens: 0` | |

- Base bodies reuse the existing shape from the negative cases (`chat`:
  model + messages + `max_completion_tokens: 16`; `responses`: model + input +
  `max_output_tokens: 16`; `messages`: model + `max_tokens: 16` + messages).
- `logprobs_present` fact: `"true"` when the chat response body has a
  non-null `choices[0].logprobs` object, else `"false"`. The `-21` probe
  records no fact (rejection expected; accepted responses still record it).
  In the profile only accepted-logprobs probes need the fact; judge compares
  only keys the profile records.
- All probes are non-streamed (`stream` omitted/false) and tiny.

### 4. `profile` subcommand

`llm-api-test profile -c <config> -o <profile.yaml> [--api-format all|chat|responses|messages] [--force]`

- `-o` is required: an empty `-o` exits 2 (`profile: -o <path> is required`).
- Loads config; requires exactly one model (`models` length 1; error exit 2
  otherwise — a profile is per model). `-m/--models` with one value allowed.
- **Baseline preflight**: for each selected format, run that format's `basic`
  case first (constructed with `Stream: false`, matching the probe transport).
  If it is not `PASS`, print the failure and exit 1 without running probes or
  writing a profile (catches bad auth / wrong model / wrong path before any
  observation is recorded as `rejected`).
- Runs the probe cases for the selected formats in case-list order against
  the config (non-streamed raw requests). For each probe result take
  `Exchanges[0]` and classify with `ClassifyExchange`:
  - `accepted` / `rejected` -> observation (`outcome`, `http_status`,
    `error_type`/`error_code` when present, `exchange.Facts`).
  - `inconclusive` / `unexpected` -> collect as failures; after the run print
    them and exit 1 **without writing** the profile.
- Writes YAML with `Version: 1`, `Model: <config model>`, `Source:
  "baseline-snapshot"`, `Generated: <UTC RFC3339>`, empty `Reviewed`, and the
  probes map. Refuses to overwrite an existing file unless `--force` (exit 2).
- Prints a short summary (`wrote <path>: N probes (A accepted, R rejected);
  review it and set reviewed: <date>`).
- Exit 0 on success.

### 4a. Basic gating for probe-only and subset runs

`runner.RunCompat` currently treats the first case of the slice as the format's
`basic` case and marks the rest `NOT_RUN` when it is not `PASS`. Probe-only
runs break under that rule (a probe's observation-only `INCONCLUSIVE` would
gate every later probe; the `profile` command's probe list would execute only
its first probe).

Rule: gating applies only when the first selected case is a `basic` case
(`cs.Name() == "basic"`). Then:
- default full-format run: `basic` is first -> gating unchanged;
- probe-only selection (`profile` command or explicit probes): no `basic` in
  the slice -> every selected case executes and is judged independently;
- arbitrary subsets whose first case is not `basic`: no gating (each selected
  case runs). Existing single-case selections are unaffected.

`profile` runs its probe cases directly (not through `RunCompat` gating) after
the per-format basic preflight.

### 5. `compatibility --profile <file>`

- New flag `--profile <path>` on the compatibility command.
- Load and validate the profile: version 1, `reviewed` non-empty; otherwise
  print an error and exit 2 (`profile <path> is not reviewed; set reviewed:
  <date> after checking`).
- Pass the loaded profile into `registry.Params.Profile` so `Format().Cases`
  builds probe cases bound to it.
- Case selection:
  - `--profile` set: probe cases are included like any other case (no args =
    all cases including probes).
  - no `--profile`: the default run (no args, or a format-namespace arg like
    `chat`) excludes `IntentProbe` cases, keeping the 35-case default;
    probes run only when a selector explicitly matches one (an argument with
    `probe-` in it, e.g. `chat:probe-temperature-0` or
    `probe-temperature-0`). Explicit probes without a profile run in
    observation-only mode (`INCONCLUSIVE`).
- Text header prints a `profile: <model> (reviewed <date>)` line when `--profile`
  is set (and the JSON report gains optional profile metadata, below).
- Exit code unchanged (strict all-PASS).

### 6. JSON report

`CompatJSONReport` gains an optional field:

```go
Profile *CompatJSONProfile `json:"profile,omitempty"`
type CompatJSONProfile struct {
    Model     string `json:"model"`
    Source    string `json:"source"`
    Generated string `json:"generated"`
    Reviewed  string `json:"reviewed"`
}
```

`BuildCompatJSON` takes the profile metadata (nil when no profile). Case
schema is unchanged: probes are ordinary cases with `intent: "probe"`,
`verdict`, and `evidence` (which now can include `facts`).

### 7. Probe inclusion in `list`

`list` enumerates `Format().Cases(Params{})` and therefore shows the probe
cases alongside the 35 existing ones. `--profile` is not needed to list them.
README documents 35 default cases + 31 probe cases.

## Calls made by the designer (check these while reading)

1. **Probes are opt-in without a profile.** Default `compatibility` stays the
   35 cases; probes run only with `--profile` or explicit selection (they
   would otherwise be `INCONCLUSIVE` and fail the strict exit code on every
   default run). Observation-only mode remains reachable by selecting a
   probe.
2. **No new absolute assertions.** Range probes make no PASS/FAIL judgment
   without a profile; type-error absolute probes are deferred (next round).
3. **Profile is baseline-generated (A2), not hand-authored**, with a human
   `reviewed` gate; `compatibility --profile` refuses unreviewed profiles.
4. **Probe list is fixed candidate values** per protocol (not derived from
   profile ranges), so no per-model boundary generation is needed; 31 probes
   (chat 13, responses 8, messages 10).
5. **Facts**: probes record response facts where acceptance alone is not the
   contract (logprobs presence on chat logprobs probes); profile compares only
   facts it records.
6. **Classification is shared**: `ClassifyExchange` is the single
   accept/reject/inconclusive/unexpected classifier; `JudgeRejection` keeps
   its exact current details by delegating to it.
7. **Profile is per model**: `profile` requires exactly one configured model;
   `compatibility --profile` does not require the config model to equal the
   profile model (baseline and supplier model IDs can differ; the profile
   model is metadata).
8. **`profile` aborts without writing** on any inconclusive/unexpected probe;
   refuses to overwrite a file without `--force`.
9. **Probe requests are non-streamed** raw JSON via the existing `SendRaw`;
   no new request types beyond fields on the base map.
10. **Case order**: probes sit after `stream-usage` and before the negative
    cases in each format.
11. **Gating applies only when the first selected case is `basic`** (see §4a);
    probe-only and non-basic subsets run every selected case. Default
    full-format runs are unchanged.
12. **`-o` is required on `profile`**; an existing file is never overwritten
    without `--force`.
13. **`profile` runs a per-format `basic` preflight (non-streamed) and aborts
    without writing** when it fails, so a bad key/model/path cannot produce an
    all-rejected snapshot.

## Open items left to the builder

- Exact placement of `ClassifyExchange`/`JudgeProbe` (both in `internal/cases`
  is fine); `internal/profile` stays a pure data package.
- Error type/code extraction details (string fields only; non-string values
  omitted) and whether to also record `error_param` (optional; not needed by
  current probes).
- How `selectTests` distinguishes explicit probe selection from default runs
  (mechanics; behavior is pinned in §5).
- Exact text of the `profile` summary and the profile metadata line.
- Mock server behavior in `internal/cmd/cmd_test.go` for probe requests
  (accept/reject rules mirroring the ranges in the probe table; chat
  `logprobs` accepted responses include a non-null `logprobs` object).
