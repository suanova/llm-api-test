# Compatibility Probe Matrix + Baseline Profile Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a baseline-generated profile snapshot and a 31-probe sampling/parameter matrix to `llm-api-test compatibility`, with a `profile` subcommand to generate the snapshot and `--profile` to judge a supplier against it.

**Architecture:** New pure-data `internal/profile` package (YAML). A shared exchange classifier and `JudgeProbe` in `internal/cases`. Probe cases live in each format package (like the negative cases) and are built only as far as `registry.Params.Profile`; `compatibility` runs them by default only when `--profile` is set or a probe is explicitly selected. A new `profile` subcommand runs a per-format non-streamed `basic` preflight, then the probes against the baseline and writes the reviewed-gated YAML. `runner.RunCompat` gates only when the first selected case is `basic`.

**Tech Stack:** Go stdlib + `gopkg.in/yaml.v3` (already a dependency), cobra, `httptest`.

**Spec:** `docs/superpowers/specs/2026-12-17-compat-probe-matrix-design.md`

## Global Constraints

- No new Go dependencies; standard library + existing `gopkg.in/yaml.v3`.
- Code comments in English; `make verify` and `make test` before every code commit.
- The 35 existing compatibility cases keep their IDs, assertions, order, and default behavior; a default `compatibility` run (no `--profile`, no probe selector) still runs exactly those 35 cases and exits 0 iff all PASS.
- No model/vendor-specific ranges in case code: every range expectation comes from the profile.
- Verdicts/intents: probes have `IntentProbe`; without a profile a probe never returns `PASS`/`FAIL` (always `INCONCLUSIVE`); missing profile entry -> `NOT_RUN` `probe not in profile`.
- Probe IDs and requests exactly as in the probe table below (31 probes: chat 13, responses 8, messages 10).
- Exit codes unchanged: 0 iff every executed case is `PASS`; 1 any non-`PASS`; 2 config/argument error.
- Work in worktree `/home/skeeey/workspace/llm-api-test/.claude/worktrees/compat-probe-matrix`, branch `worktree-compat-probe-matrix`.

## Review Focus

1. **Basic gating on probe-only/subset runs**: selecting only probes (or any subset whose first case is not `basic`) must execute every selected case, not gate the rest to `NOT_RUN`; the default full run keeps gating. Tests: Task 3 (`TestRunCompatNoGatingWithoutBasic`), Task 5 profile generation (all 31 probes run).
2. **Bad baseline in `profile`**: wrong key/model/path makes the per-format `basic` preflight fail (or a probe comes back 5xx/transport) -> `profile` exits 1 and writes no file. Tests: Task 5 (`TestProfilePreflightAbort`, `TestProfileAbortsOnInconclusiveProbe`).
3. **Unreviewed / missing-entry profile**: `compatibility --profile` with empty `reviewed` exits 2; a probe missing from the profile is `NOT_RUN` (`probe not in profile`), never silent PASS. Tests: Task 6.
4. **Supplier drift**: profile says accepted but supplier rejects (e.g. temperature 0 rejected), profile says rejected but supplier accepts (e.g. temperature 2.1 accepted), or accepted with mismatched fact (logprobs accepted but not returned) -> `FAIL` with a clear detail. Tests: Task 4 format probe tests + Task 6 mismatch test.
5. **Default behavior unchanged / observation-only**: default compatibility runs 35 cases with no probe IDs; explicitly selecting a probe without `--profile` yields `INCONCLUSIVE` with observed outcome + evidence. Tests: Task 4 filter tests + Task 6.

---

### Task 1: `internal/profile` package

**Files:**
- Create: `internal/profile/profile.go`
- Test: `internal/profile/profile_test.go`

**Interfaces:**
```go
package profile

const Version = 1

type Profile struct {
    Version    int                         `yaml:"version"`
    Model      string                      `yaml:"model"`
    Source     string                      `yaml:"source"`
    Generated  string                      `yaml:"generated"`
    Reviewed   string                      `yaml:"reviewed,omitempty"`
    ReviewNote string                      `yaml:"review_note,omitempty"`
    Probes     map[string]ProbeObservation `yaml:"probes"`
}

type ProbeObservation struct {
    Outcome    string            `yaml:"outcome"` // accepted | rejected
    HTTPStatus int               `yaml:"http_status"`
    ErrorType  string            `yaml:"error_type,omitempty"`
    ErrorCode  string            `yaml:"error_code,omitempty"`
    Facts      map[string]string `yaml:"facts,omitempty"`
}

func Load(path string) (*Profile, error) // error on unreadable/malformed YAML, Version != 1, or empty Probes
func Save(path string, p *Profile) error // MkdirAll parent dir, marshal YAML, write 0644
func (p *Profile) IsReviewed() bool      // p.Reviewed != ""
```

- [ ] **Step 1: Write failing tests** in `internal/profile/profile_test.go`: `TestSaveLoadRoundTrip` (all fields incl. `Facts`), `TestLoadRejectsBadVersion` (`version: 2` -> error), `TestLoadRejectsEmptyProbes` -> error, `TestLoadMissingFile` error, `TestIsReviewed` ("" false, "2026-12-17" true).
- [ ] **Step 2: Run** `go test ./internal/profile` — expected: build failure (undefined symbols).
- [ ] **Step 3:** Implement `internal/profile/profile.go` as specified.
- [ ] **Step 4: Run** `make verify && make test` — expected: PASS.
- [ ] **Step 5: Commit** `git add -A && git commit -m "feat(profile): add baseline profile snapshot format"`

---

### Task 2: Shared exchange classifier, `JudgeProbe`, `Exchange.Facts`, `Params.Profile`

**Files:**
- Modify: `internal/registry/exchange.go` (add `Facts map[string]string \`json:"facts,omitempty"\`` to `Exchange`)
- Modify: `internal/registry/registry.go` (add `Profile *profile.Profile` to `Params`; import `llm-api-test/internal/profile`)
- Modify: `internal/cases/compat.go` (add `ClassifyExchange`; make `JudgeRejection` delegate without changing its details)
- Create: `internal/cases/probe.go` (`JudgeProbe`)
- Test: `internal/cases/compat_test.go`, `internal/cases/probe_test.go`

**Interfaces:**
```go
// internal/cases/compat.go
const (
    OutcomeAccepted     = "accepted"
    OutcomeRejected     = "rejected"
    OutcomeInconclusive = "inconclusive"
    OutcomeUnexpected   = "unexpected"
)

// ClassifyExchange classifies one exchange. errType/errCode are extracted from
// ex.Error when they are JSON string fields.
func ClassifyExchange(ex registry.Exchange) (kind, detail, errType, errCode string)

// internal/cases/probe.go
func JudgeProbe(p *profile.Profile, id string, ex registry.Exchange) *registry.CompatResult
```

`ClassifyExchange` rules:
- `ex.Incomplete || ex.HTTPStatus == 0` -> `inconclusive`, detail `did not complete` (+ `: <Err>` when `Err != ""`).
- 408/429 -> `inconclusive`, detail `HTTP <n>; rejection not verified`.
- 2xx with `ex.Err != ""` -> `unexpected`, detail `malformed 2xx: <Err>`.
- 2xx otherwise -> `accepted`, detail `HTTP <n>`.
- 4xx with `ValidErrorMember(ex.Error)` -> `rejected`, detail `HTTP <n>, error present`.
- 4xx without -> `unexpected`, detail `HTTP <n>, without error object`.
- else (3xx/5xx) -> `unexpected`, detail `HTTP <n>`.

`JudgeRejection` delegation: `inconclusive` -> INCONCLUSIVE with classifier detail; `rejected` -> PASS `rejected as expected (HTTP <n>, error present)`; `unexpected` with 4xx -> FAIL `rejected (HTTP <n>) without error object`; otherwise FAIL `expected rejection, got HTTP <n>` (identical to today; all existing `TestJudgeRejection` rows must pass unchanged).

`JudgeProbe`:
- helper builds results with `Exchanges: []registry.Exchange{ex}` and `Raw: ex.Raw`.
- `p == nil` -> `VerdictInconclusive`, detail `observed <kind> (<detail>)` (never PASS/FAIL).
- no `p.Probes[id]` -> `VerdictNotRun`, detail `probe not in profile`.
- classifier `inconclusive` -> `VerdictInconclusive`, detail `<detail>`.
- classifier `unexpected` -> `VerdictFail`, detail `profile <outcome>, got <detail>`.
- `kind != obs.Outcome` -> `VerdictFail`, detail `profile <outcome>, got <kind> (<detail>)`.
- for each key in `obs.Facts` (sorted): missing/different `ex.Facts[key]` -> `VerdictFail`, detail `fact <key>: profile <want>, got <got>` (`got` quoted with `%q`).
- else `VerdictPass`, detail `matches profile: <kind> (<detail>)`.

- [ ] **Step 1: Write failing tests**
  - In `internal/cases/compat_test.go` add `TestClassifyExchange`: accepted 200 (`HTTP 200`); rejected 401 object (`HTTP 401, error present`, errType/errCode extracted); 400 empty-object -> unexpected; 400 HTML -> unexpected; 408/429 -> inconclusive (`rejection not verified`); 500 -> unexpected (`HTTP 500`); 302 -> unexpected; incomplete -> inconclusive (`did not complete`); 200 with `Err:"bad json"` -> unexpected (`malformed 2xx`).
  - In `internal/cases/probe_test.go`: `TestJudgeProbeObservationOnly` (nil profile: accepted -> INCONCLUSIVE detail `observed accepted (HTTP 200)`; rejected -> `observed rejected (HTTP 400, error present)`); `TestJudgeProbeMissing` -> NOT_RUN `probe not in profile`; `TestJudgeProbeMatch` (accepted matches; rejected matches); `TestJudgeProbeMismatch` (profile accepted vs rejected -> FAIL `profile accepted, got rejected`; profile rejected vs accepted -> FAIL); `TestJudgeProbeFacts` (matching fact PASS; want `"true"` got `"false"` -> FAIL `fact logprobs_present`; missing observed fact -> FAIL); `TestJudgeProbeUnexpected` (profile accepted vs 500 -> FAIL); `TestJudgeProbeInconclusive` (profile accepted vs transport -> INCONCLUSIVE).
  - Existing `TestJudgeRejection` rows must stay green.
- [ ] **Step 2: Run** `go test ./internal/cases ./internal/registry` — expected compile failures.
- [ ] **Step 3:** Implement `ClassifyExchange` + delegate `JudgeRejection`; add `Exchange.Facts`; add `Params.Profile`; implement `JudgeProbe`.
- [ ] **Step 4: Run** `make verify && make test` — expected: PASS (all existing tests unchanged).
- [ ] **Step 5: Commit** `git commit -am "feat(compat): add exchange classifier, probe judge and profile params"`

---

### Task 3: Runner gating only when the first selected case is `basic`

**Files:**
- Modify: `internal/runner/runner.go`
- Test: `internal/runner/metrics_test.go`

**Interfaces:**
- `RunCompat` gates only when `len(cases) > 0 && cases[0].Name() == "basic"`; otherwise every selected case executes and its verdict stands. Update its doc comment.

- [ ] **Step 1: Write failing test** `TestRunCompatNoGatingWithoutBasic` in `internal/runner/metrics_test.go`: cases `[fake "probe-a" res INCONCLUSIVE, fake "probe-b" res PASS]`; assert both executed (`run == 2`) and verdicts preserved (`results[1].Result.Verdict == PASS`). Keep `TestRunCompatGating` (first case named `basic`) passing unchanged.
- [ ] **Step 2: Run** `go test ./internal/runner/ -run TestRunCompat` — expected: `TestRunCompatNoGatingWithoutBasic` fails (`cases executed 1 times, want 2`).
- [ ] **Step 3:** Implement the gating condition change in `RunCompat`.
- [ ] **Step 4: Run** `make verify && make test` — expected: PASS.
- [ ] **Step 5: Commit** `git commit -am "fix(runner): gate compatibility cases only behind a basic case"`

---

### Task 4: Probe cases for all three formats + default-run probe filtering

**Files:**
- Create: `internal/chat/probe.go`, `internal/responses/probe.go`, `internal/messages/probe.go`
- Modify: `internal/chat/cases.go`, `internal/responses/cases.go`, `internal/messages/cases.go` (insert `probeCases(client, p.Profile)...` after `&StreamUsageCase{...}`, before `negativeCases`)
- Modify: `internal/cmd/compatibility.go` (probe filtering for default runs)
- Test: `internal/chat/probe_test.go`, `internal/responses/probe_test.go`, `internal/messages/probe_test.go`, `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Each format:
```go
type probeCase struct {
    client  *Client
    profile *profile.Profile
    id, name, desc string
    body    func(model string) map[string]any
    facts   func(res *Result) map[string]string
}
// CompatCase: ID/Name/Desc; Intent() -> registry.IntentProbe
// Run: marshal body -> client.SendRaw(ctx, body, registry.AuthDefault);
//      if res == nil -> cases.Fail("request failed: %v", err);
//      if facts != nil { if f := facts(res); len(f) > 0 { res.Exchange.Facts = f } }
//      return cases.JudgeProbe(c.profile, c.id, res.Exchange)
func probeCases(client *Client, prof *profile.Profile) []registry.CompatCase
```
- Bodies build on the existing unexported base-body helpers (`chatBaseBody`, `responsesBaseBody`, `messagesBaseBody`) from the negative-case files.
- Probe table (IDs, request change, facts):
  - chat (13): `chat:probe-temperature-0` (`temperature: 0`), `chat:probe-temperature-2` (`temperature: 2`), `chat:probe-temperature-below` (`temperature: -0.1`), `chat:probe-temperature-above` (`temperature: 2.1`), `chat:probe-top_p-0` (`top_p: 0`), `chat:probe-top_p-1` (`top_p: 1`), `chat:probe-top_p-above` (`top_p: 1.1`), `chat:probe-stop-16` (`stop` list of 16 strings `stop_0`..`stop_15`), `chat:probe-stop-17` (17 items), `chat:probe-logprobs-0` (`logprobs: true`, `top_logprobs: 0`, fact `logprobs_present`), `chat:probe-logprobs-20` (`logprobs: true`, `top_logprobs: 20`, fact `logprobs_present`), `chat:probe-logprobs-21` (`logprobs: true`, `top_logprobs: 21`, no fact), `chat:probe-max-tokens-0` (`max_completion_tokens: 0`).
  - responses (8): `responses:probe-temperature-0`/`-2`/`-below` (`-0.1`)/`-above` (`2.1`), `responses:probe-top_p-0`/`-1`/`-above` (`1.1`), `responses:probe-max-tokens-0` (`max_output_tokens: 0`).
  - messages (10): `messages:probe-temperature-0`/`-1`/`-below` (`-0.1`)/`-above` (`1.1`), `messages:probe-top_p-0`/`-1`/`-above` (`1.1`), `messages:probe-stop-16` (`stop_sequences` 16 items), `messages:probe-stop-17` (17 items), `messages:probe-max-tokens-0` (`max_tokens: 0`).
- `logprobs_present` fact (chat): `"true"` when the raw body has `choices[0].logprobs` non-null, else `"false"` (parse `Exchange`/`res.Raw` with `httpx.JSONMember`).
- Probe filtering in `internal/cmd/compatibility.go`:
```go
// filterProbes drops IntentProbe cases unless keepProbes or an argument
// explicitly names the probe (arg == cs.ID() or arg == cs.Name()).
func filterProbes(sel map[string][]registry.CompatCase, keepProbes bool, tests []string) map[string][]registry.CompatCase
```
`runCompatibility` calls `filterProbes(sel, false, tests)` for now (Task 6 passes `prof != nil`).

- [ ] **Step 1: Write failing tests**
  - Per format `probe_test.go`: mock server applying the ranges (chat/responses temperature in [0,2], messages in [0,1]; top_p in [0,1]; stop/stop_sequences len <= 16; top_logprobs 0..20; zero output cap rejected) and returning `choices[0].logprobs` non-null for accepted chat logprobs requests. Assert:
    - with a matching `*profile.Profile` (entries for all format probes): every probe `PASS`; build profile from mock by listing expected accepted/rejected ids.
    - request shape table: decode each probe's raw body and assert the expected field value (e.g. `temperature == -0.1`, len(stop) == 16, `max_completion_tokens == 0`).
    - `nil` profile: accepted probe -> `INCONCLUSIVE` detail `observed accepted`; rejected probe -> `INCONCLUSIVE` detail `observed rejected`; `Intent() == registry.IntentProbe`.
    - profile fact mismatch: accepted logprobs probe whose mock response omits `logprobs` -> `FAIL` detail `fact logprobs_present`.
    - `Format().Cases(Params{Profile: nil})` includes probe IDs after `stream-usage` and before the negative IDs.
  - `internal/cmd/compatibility_filter_test.go`: `TestFilterProbes` — no args + keepProbes false drops probe cases; explicit `chat:probe-temperature-0` keeps that probe; bare `probe-temperature-0` keeps it; format arg `chat` drops probes; keepProbes true keeps all.
- [ ] **Step 2: Run** `go test ./internal/chat ./internal/responses ./internal/messages ./internal/cmd` — expected compile/test failures.
- [ ] **Step 3:** Implement probe files, format registration, and `filterProbes` + call in `runCompatibility`.
- [ ] **Step 4: Run** `make verify && make test` — expected: PASS (cmd default tests still 35 cases green).
- [ ] **Step 5: Commit** `git commit -am "feat(compat): add sampling probe cases per format"`

---

### Task 5: `profile` subcommand + probe-aware cmd test mock

**Files:**
- Create: `internal/cmd/profile.go` (new command `profile` + `runProfile`)
- Modify: `internal/cmd/root.go` (register `newProfileCmd()`)
- Modify: `internal/cmd/cmd_test.go` (`apiMockHandler`: probe range validation + logprobs response)
- Test: `internal/cmd/profile_test.go` (or cmd_test.go additions)

**Interfaces:**
- `newProfileCmd()`: `Use: "profile"`, flags `--api-format` (default `all`) and `--force` (bool). Uses persistent `-o` (`outPath`) and `-c`.
- `runProfile(cmd, apiFormat string, force bool) int`:
  - `outPath == ""` -> stderr `profile: -o <path> is required`, exit 2.
  - config load; `len(cfg.Models) != 1` -> stderr `profile is per model: configure exactly one model`, exit 2.
  - resolve formats.
  - per format preflight: build `p := registry.Params{Config: cfg, Stream: false, Debug: debugWriter()}`; find case with `Name() == "basic"`; run it; if verdict != PASS print `preflight <format>: <verdict> <detail>` and exit 1 without writing.
  - run each `IntentProbe` case of `f.Cases(p)` (order preserved): take `res.Exchanges[0]`, `cases.ClassifyExchange(ex)`:
    - accepted/rejected -> `profile.ProbeObservation{Outcome: kind, HTTPStatus: ex.HTTPStatus, ErrorType: errType, ErrorCode: errCode, Facts: ex.Facts}`.
    - inconclusive/unexpected -> append failure `(probe id, detail)`.
  - any failures -> print each, exit 1, no file written.
  - overwrite guard: if `!force` and file exists -> stderr error, exit 2.
  - build `profile.Profile{Version: 1, Model: cfg.Models[0], Source: "baseline-snapshot", Generated: time.Now().UTC().Format(time.RFC3339), Probes: obs}`; `profile.Save(outPath, &p)`.
  - stdout summary: `wrote <path>: N probes (A accepted, R rejected); review it and set reviewed: <YYYY-MM-DD>`; exit 0.
- `apiMockHandler` probe handling (in `cmd_test.go`), after auth/model/required-field validation and before typed decode/serve:
  - raw body `temperature` (float): reject 400 `param: "temperature"` if out of [0,2] for chat/responses or [0,1] for messages.
  - `top_p` out of [0,1] -> 400 `top_p`.
  - `stop` / `stop_sequences` array length > 16 -> 400 param `stop` / `stop_sequences`.
  - `top_logprobs` present and not an integer in [0,20] -> 400 `top_logprobs`.
  - `max_completion_tokens == 0`, `max_output_tokens == 0`, or `max_tokens == 0` -> 400 for that param.
  - chat request with `logprobs: true` (accepted): serve a non-streamed JSON response whose `choices[0].logprobs` is a non-null object, `finish_reason: "stop"`, standard usage with `total_tokens: 15`.

- [ ] **Step 1: Write failing tests** in `internal/cmd`:
  - `TestProfileGenerate`: `runRoot("--config", cfg, "-o", out, "profile")` -> exit 0; `profile.Load(out)` succeeds; `Version==1`, `Model=="m1"`, `Source=="baseline-snapshot"`, `Reviewed==""`, `len(Probes)==31`; spot checks: `chat:probe-temperature-2` accepted, `chat:probe-temperature-above` rejected with `ErrorType=="invalid_request_error"`, `responses:probe-max-tokens-0` rejected, `messages:probe-temperature-1` accepted, `chat:probe-logprobs-20` accepted with `Facts["logprobs_present"]=="true"`, `chat:probe-logprobs-21` rejected.
  - `TestProfileRequiresOut`: run without `-o` -> exit 2, output contains `-o <path> is required`.
  - `TestProfileRequiresSingleModel`: config with `models: [m1, m2]` -> exit 2, output contains `exactly one model`.
  - `TestProfileRefusesOverwrite`: run twice without `--force` -> second exit 2; with `--force` -> exit 0.
  - `TestProfilePreflightAbort`: server always 401 error JSON -> exit 1, no file written, output mentions `preflight`.
  - `TestProfileAbortsOnInconclusiveProbe`: wrapper handler delegating to `apiMockHandler` but returning 500 for any body containing `"temperature"` -> exit 1, no file written.
- [ ] **Step 2: Run** `go test ./internal/cmd -run 'TestProfile'` — expected failures.
- [ ] **Step 3:** Implement `profile.go`, root registration, and `apiMockHandler` probe rules.
- [ ] **Step 4: Run** `make verify && make test` — expected: PASS.
- [ ] **Step 5: Commit** `git commit -am "feat(profile): add baseline profile generation subcommand"`

---

### Task 6: `compatibility --profile` comparison + JSON profile metadata

**Files:**
- Modify: `internal/runner/json.go` (`CompatJSONProfile`, `CompatJSONReport.Profile`)
- Modify: `internal/cmd/compatibility.go` (`--profile` flag, reviewed gate, `Params.Profile`, `filterProbes(sel, prof != nil, tests)`, text header line, JSON profile field)
- Test: `internal/cmd/compatibility_profile_test.go` (or cmd_test.go additions)

**Interfaces:**
```go
// internal/runner/json.go
type CompatJSONProfile struct {
    Model     string `json:"model"`
    Source    string `json:"source"`
    Generated string `json:"generated"`
    Reviewed  string `json:"reviewed"`
}
// CompatJSONReport gains: Profile *CompatJSONProfile `json:"profile,omitempty"`
```
- `--profile <path>` flag on `newCompatibilityCmd`; `runCompatibility(cmd, tests, apiFormat, profilePath)`:
  - `profilePath != ""`: `profile.Load`; error -> stderr, exit 2; `!prof.IsReviewed()` -> stderr `profile <path> is not reviewed; set reviewed: <date> after checking`, exit 2.
  - `p.Profile = prof`; `sel = filterProbes(sel, prof != nil, tests)`.
  - text header after the `base_url ... model ...` line: `profile: <model> (reviewed <date>)`.
  - after `BuildCompatJSON`, when `prof != nil` set `rep.Profile = &runner.CompatJSONProfile{...}` (keep `BuildCompatJSON` signature unchanged). Existing runner JSON tests untouched.
  - Default run (no `--profile`, no probe selector): probes dropped, 35 cases unchanged.

- [ ] **Step 1: Write failing tests** in `internal/cmd`:
  - `TestCompatibilityProfileMatch`: generate a profile from `apiMockHandler`, `profile.Load` -> set `Reviewed="2026-12-17"` -> `profile.Save`; run `--config cfg --profile out -o report.json compatibility` -> exit 0; stdout shows `profile: m1 (reviewed 2026-12-17)`; JSON report has 66 cases (35 + 31 probes) all PASS, probes `intent == "probe"`, `profile` metadata matches.
  - `TestCompatibilityProfileUnreviewed`: same profile without setting `reviewed` -> exit 2, stderr contains `is not reviewed`.
  - `TestCompatibilityProfileMismatch`: profile generated then one entry flipped (`chat:probe-temperature-0` -> rejected) and reviewed; run `--profile out compatibility chat:probe-temperature-0` -> exit 1, output contains `FAIL` and `profile rejected, got accepted`.
  - `TestCompatibilityProfileMissingProbe`: profile with `Probes: map[string]profile.ProbeObservation{"chat:probe-top_p-0": ...}` reviewed; run `--profile out compatibility chat:probe-temperature-0` -> exit 1, `NOT_RUN`, detail `probe not in profile`.
  - `TestCompatibilityProbeObservationWithoutProfile`: `compatibility chat:probe-temperature-0` (no profile, no `-o`) -> exit 1, output contains `INCONCLUSIVE` and `observed accepted`; with `-o report.json` the case has non-empty `evidence` with `http_status: 200`.
  - `TestCompatibilityDefaultExcludesProbes`: default run output contains none of `chat:probe-`, `responses:probe-`, `messages:probe-`.
- [ ] **Step 2: Run** `go test ./internal/cmd -run 'TestCompatibilityProfile|TestCompatibilityProbe|TestCompatibilityDefault'` — expected failures.
- [ ] **Step 3:** Implement JSON metadata, `--profile` flag/load/gate/header/filter, and report metadata assignment.
- [ ] **Step 4: Run** `make verify && make test` — expected: PASS.
- [ ] **Step 5: Commit** `git commit -am "feat(compat): judge probes against a reviewed baseline profile"`

---

### Task 7: Documentation and final verification

**Files:**
- Modify: `README.md` (compatibility section: 35 default cases + 31 probe cases; probe table summary; `profile` subcommand usage and YAML example; `--profile` flag; reviewed gate; exit codes unchanged)
- Modify: `docs/design.md` (subcommand list adds `profile`; compatibility section probe matrix + profile; `CompatJSONReport.Profile`; `Params.Profile`; gating rule; case-count notes)
- Modify: `.claude/skills/llm-api-test/SKILL.md` (`profile` command + `--profile` flow in the compatibility section; counts 35 default + 31 probe cases; how to generate/review a profile and diff evidence with the skill)

**Interfaces:** none (docs only).

- [ ] **Step 1:** Update the three docs as listed. Keep existing compatibility tables intact and add a probe table / profile section; document the reviewed gate and that probes are opt-in without a profile.
- [ ] **Step 2: Run** `make verify && make test && go test -count=1 ./...` — expected: PASS, 0 lint issues; `go run ./cmd/llm-api-test list | grep -c 'probe-'` prints `31`.
- [ ] **Step 3: Commit** `git add -A && git commit -m "docs: document probe matrix and baseline profiles"`

---

## Self-Review Notes

- Spec §1 profile format -> Task 1. §2 classifier/JudgeProbe/Facts -> Task 2. §4a gating -> Task 3. §3 probe suite + §5 filter mechanics -> Task 4. §4 `profile` subcommand -> Task 5. §5 `--profile` + §6 JSON report -> Task 6. Docs/tests -> Task 7 plus per-task tests.
- `BuildCompatJSON` keeps its signature; `cmd` assigns `rep.Profile` directly (avoids churn in runner JSON callers/tests).
- Probe registration uses `registry.Params.Profile`; `list` shows all 66 cases after Task 4, default `compatibility` filters probes unless `--profile` is set or an argument names a probe.
- `profile` uses `params.Stream = false` for both the preflight basic case and probes; probes always use `SendRaw` (non-streamed).
- The `profile` subcommand does not reuse `RunCompat` (it runs the preflight basic case and then the probes directly), so Task 3's gating rule is needed for `compatibility` probe selections, not for `profile`.
