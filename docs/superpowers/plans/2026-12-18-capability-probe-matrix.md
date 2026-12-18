# Capability Probe Matrix Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add 93 model-capability probes (chat 29, responses 44, messages 20) to the compatibility probe matrix, add the `--profile` model-name warning, regenerate the DeepSeek official baseline profile and update docs/evidence.

**Architecture:** Extend each format's `probeCases` with request-level capability probes that reuse the existing `probeCase` -> `probe` YAML v1 snapshot -> `JudgeProbe` flow. Responses and messages `probeCase` gain the same `facts` callback chat already has. A small `probeCapabilityReject` test-mock helper and payload updates keep the CLI tests deterministic. `compatibility --profile` warns (does not fail) when `profile.model` differs from a configured model. No profile schema or CLI flag changes.

**Tech Stack:** Go 1.26, cobra CLI, `gopkg.in/yaml.v3`, `httptest` mocks; `make verify` + `go test ./...`.

**Spec:** `docs/superpowers/specs/2026-12-18-capability-probe-matrix-design.md` (read it first; exact probe IDs, request deltas and facts live in its "Probe inventory" sections).

## Global Constraints

- Go 1.26; stdlib + `gopkg.in/yaml.v3` only; code comments and commit messages in English.
- Run `make verify` and `go test -count=1 ./...` before code commits.
- Profile schema stays `version: 1`; CLI flags unchanged; probe requests are non-streamed via `SendRaw`; facts only on 2xx responses and values are `"true"` / `"false"`.
- Probe IDs and request deltas must match the spec inventory exactly. Final probe counts: chat 42, responses 52, messages 30, total 124 (35 default cases + 124 probes = 159 compatibility cases with a full profile).
- `--profile` model mismatch is a warning printed in the text output, never an error/exit-code change.
- Out of scope: vision probes, semantic assertions, Files/prefix/FIM, profile schema changes.
- Branch `feat/capability-probes` is based on the PR #29 baseline commit; rebase onto `upstream/main` after #29 merges before opening the feature PR.

## Review Focus

- A supplier deployment model name differs from the profile's official model name (`deepseek-flash` vs `deepseek-v4.1-flash-1214`): comparison must print a warning and still judge probes. Pinned by `TestCompatibilityProfileModelWarning` (Task 4).
- An old 31-probe profile is used with the new code: new probes must be `NOT_RUN`, and the retired `chat:probe-max-tokens-0` ID must not be judged against the new `max_tokens: 0` request. Pinned by `TestCompatibilityOldProfileProbeNotRun` (Task 1).
- A supplier's response differs in a recorded fact (`reasoning_present`, `tool_call_present`) while the outcome matches: must `FAIL` with the fact mismatch detail. Pinned by fact-mismatch assertions in Tasks 1-3.
- A probe request is rejected with 4xx lacking an error object, or returns an unexpected 5xx: `profile` must not write a misleading snapshot. Covered by existing `ClassifyExchange` tests; profile generation still aborts on `OutcomeUnexpected`.
- A configured model name differs from `profile.model`: warning is printed in the text output and the probe run still completes with the same exit code (no error). Pinned by `TestCompatibilityProfileModelWarning` (Task 4).

---

### Task 1: Chat capability probes

**Files:**
- Modify: `internal/chat/probe.go`
- Modify: `internal/chat/probe_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Consumes: existing `probeCase`, `chatBaseBody`, `cases.JudgeProbe`, `registry.Exchange.Facts`.
- Produces (all in `internal/chat/probe.go`, unexported):
  - `chatCapabilityBody(model, prompt string) map[string]any` — `{model, messages:[{role:"user",content:prompt}], max_tokens: 256}`.
  - `chatReasoningPresent(res *Result) map[string]string` — nil unless `res != nil && res.Exchange.HTTPStatus` is 2xx; returns `{"reasoning_present": "true"}` when `res.ReasoningContent != ""`, else `"false"`.
  - `chatToolCallPresent(res *Result) map[string]string` — same 2xx guard; `{"tool_call_present": "true"|"false"}` from `len(res.ToolCalls) > 0`.
  - Probe cases: implement the 29 new chat probes exactly per spec §"Chat (13 existing + 29 new = 42)"; rename `probe-max-tokens-0` -> `probe-max-completion-tokens-0` (same body `max_completion_tokens: 0`); new official-field probes are `probe-max-tokens-field-0` and `probe-max-tokens-field-below`.

**Steps:**

- [ ] **Step 1: Write the failing chat tests** in `internal/chat/probe_test.go`:
  - Update `chatProbeProfile()` rejected map with the mock's chat capability rejections: `probe-reasoning-effort-invalid`, `probe-tool-name-129`, `probe-tool-name-invalid`, `probe-tool-name-duplicate`, `probe-response-format-json-schema`, `probe-response-format-invalid`, `probe-max-tokens-field-0`, `probe-max-tokens-field-below`, `probe-user-id-513`, `probe-user-id-invalid` (plus the existing 6). Facts for accepted probes: `reasoning_present` true on `probe-reasoning-effort-low/high/max/minimal` and `probe-thinking-enabled`, false on `probe-reasoning-effort-none` and `probe-thinking-disabled`; `tool_call_present` false on `probe-tool-choice-none`, true on `probe-tool-choice-required`, `probe-tool-choice-named`, `probe-multi-tool`, `probe-tool-thinking`.
  - Extend `newChatProbeServer` to validate capability fields (same rules as the cmd mock below) and return `reasoning_content: "thinking"` when the request has reasoning_effort != "none" (or `thinking.type == "enabled"`), plus a `tool_calls` reply naming the first requested function tool when tools are present and `tool_choice != "none"` (use `get_weather` args only for `get_weather`; otherwise args `{"code":"probe","count":1,"ok":true}`).
  - Change `TestChatProbesMatchProfile` expected count from 13 to 42 and assert every probe PASSes.
  - Add `TestChatProbeRequestShapes` entries for: `probe-reasoning-effort-low` (`reasoning_effort == "low"`), `probe-thinking-enabled` (`thinking.type == "enabled"`), `probe-tool-choice-named` (object shape `{type:function, function:{name:record}}`), `probe-response-format-json-schema` (`response_format.json_schema.name == "probe"`), `probe-max-tokens-field-0` (`max_tokens == 0`), `probe-max-tokens-field-below` (`max_tokens == -1`), `probe-user-id-512` (len 512), `probe-user-id-invalid`, `probe-frequency-penalty` (`0.5`); assert old `chat:probe-max-tokens-0` is gone and `chat:probe-max-completion-tokens-0` sends `max_completion_tokens: 0`.
  - Add `TestChatProbeFactMismatch`: run `probe-reasoning-effort-high` against a server omitting `reasoning_content` while the fixture profile expects `reasoning_present: "true"`; assert verdict `FAIL` and detail contains `fact reasoning_present`.
  - Run: `go test ./internal/chat -run Probes` — expected FAIL (count/probes missing).

- [ ] **Step 2: Implement the chat probes** in `internal/chat/probe.go`:
  - Add `chatCapabilityBody`, the two fact helpers, and the 29 new `mk(...)` entries from the spec. Use `chatCapabilityBody` for all new probes; add `reasoning_effort: "none"` for non-thinking probes; omit/override it for the reasoning/thinking probes. Tool probes share a `recordTool` fixture map per spec; tool schema boundary probes clone it.
  - Rename the existing `probe-max-tokens-0` case to `probe-max-completion-tokens-0` (`desc: "POST /v1/chat/completions probe max_completion_tokens=0"`).
  - Run: `go test ./internal/chat -run Probes` — expected PASS.

- [ ] **Step 3: Extend the cmd test mock** in `internal/cmd/cmd_test.go`:
  - In `probeRangeReject`, reject `max_completion_tokens` / `max_output_tokens` / `max_tokens` when `n <= 0` (covers the new -1 probes).
  - Add `probeCapabilityReject(path string, raw map[string]json.RawMessage) (msg, param string)` and call it immediately after `probeRangeReject` in `apiMockHandler`. Task 1 adds the chat branch (`strings.HasSuffix(path, "/chat/completions")`):
    - `reasoning_effort`: reject unless in `{none, low, high, max, minimal, medium, xhigh, ultra}`.
    - `thinking.type`: reject unless `enabled` or `disabled`.
    - `tools`: each `function.name` must be non-empty, `<= 128`, match `^[a-zA-Z0-9_-]+$`; reject duplicates.
    - `response_format.type`: reject unless `text` or `json_object`.
    - `user_id`: string matching `^[a-zA-Z0-9_-]+$` and length `<= 512`.
  - Add `jsonWithout(raw map[string]json.RawMessage, keys ...string) []byte` (re-marshal a copy with keys removed). Use it to decode the chat `chat.Request` in the mock handler (strips `tool_choice`, which probes send as an object while `chat.Request.ToolChoice` is a string); decide tool-call behaviour from `raw`.
  - Change `chatPayload` to take `(req *chat.Request, raw map[string]json.RawMessage)` and update the call site. Keep existing branches; adjust the `len(req.Tools) > 0` branch:
    - tool-message closure branch stays first (returns RCPT_91);
    - if raw `tool_choice` is `"none"` -> return a plain `pong` text payload (no tool calls);
    - otherwise return a `tool_calls` payload for the first tool's function name (use existing `get_weather` call when the name is `get_weather`; args `{"code":"probe","count":1,"ok":true}` otherwise).
    - For probe facts, include `"reasoning_content":"thinking"` in JSON chat message payloads when raw has `reasoning_effort` != `"none"` or `thinking.type == "enabled"` (stream events may stay unchanged; probes are non-streamed).
  - Update counts: `profile_test.go` 31 -> 60 probes and `"60 probes"`; `compatibility_profile_test.go` total 66 -> 95 (`35 + 60`) and probes 31 -> 60; `compatibility_filter_test.go` probes 31 -> 60 and chat cases 24 -> 53.
  - Add `TestCompatibilityOldProfileProbeNotRun` to `internal/cmd/compatibility_profile_test.go`: save a reviewed profile containing only `chat:probe-max-tokens-0` (outcome accepted, HTTP 200); run `compatibility --profile <p> chat:probe-max-completion-tokens-0`; expect exit 1, and output contains `NOT_RUN` + `probe not in profile` (no `FAIL`).
  - Run: `go test ./internal/cmd` — expected PASS.

- [ ] **Step 4: Verify and commit**
  - Run: `make verify` — expected 0 issues.
  - Run: `make test` — expected all pass.
  - Commit:
    ```bash
    git add internal/chat/probe.go internal/chat/probe_test.go internal/cmd/cmd_test.go internal/cmd/profile_test.go internal/cmd/compatibility_profile_test.go internal/cmd/compatibility_filter_test.go
    git commit -m "feat(probes): add chat capability probes"
    ```

---

### Task 2: Responses capability probes

**Files:**
- Modify: `internal/responses/probe.go`
- Modify: `internal/responses/probe_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Consumes: Task 1's `jsonWithout` and `probeCapabilityReject` hooks in `internal/cmd/cmd_test.go`; `probeRangeReject` `<= 0` max-token rule; `probeCase` pattern.
- Produces (in `internal/responses/probe.go`):
  - `probeCase` gains `facts func(*Result) map[string]string`; `Run` sets `res.Exchange.Facts` before `cases.JudgeProbe` (same as chat).
  - `responsesCapabilityBody(model, prompt string) map[string]any` — `{model, input: prompt, max_output_tokens: 256, reasoning: {effort: "none"}}`.
  - `responsesReasoningPresent(res *Result) map[string]string` — 2xx guard; true when any `res.OutputItems` JSON object has `"type":"reasoning"`.
  - `responsesToolCallPresent(res *Result) map[string]string` — 2xx guard; `len(res.ToolCalls) > 0`.
  - Probe cases: the 44 new responses probes exactly per spec §"Responses (8 existing + 44 new = 52)".

**Steps:**

- [ ] **Step 1: Write the failing responses tests** in `internal/responses/probe_test.go`:
  - Update `responsesProbeProfile()` rejected map with mock rejections: `probe-reasoning-effort-invalid`, `probe-text-format-invalid`, `probe-tool-name-129`, `probe-tool-name-invalid`, `probe-tool-name-duplicate`, `probe-custom-unknown`, `probe-max-tokens-below`, `probe-user-513`, `probe-user-invalid` (plus existing 4; `probe-top-logprobs-21` is already rejected by the existing `>20` rule — add it). Facts: `reasoning_present` true on `probe-reasoning-effort-low/high/max` and `probe-reasoning-default`, false on `probe-reasoning-effort-none`; `tool_call_present` false on `probe-tool-choice-none`, true on `probe-tool-choice-required`, `probe-tool-choice-named`, `probe-multi-tool`.
  - Extend `newResponsesProbeServer` for capability rules and payloads (reasoning item when reasoning is absent or effort != none; no reasoning item for effort none; function_call when function tools exist and raw `tool_choice != "none"`; text otherwise).
  - Change `TestResponsesProbesMatchProfile` expected count 8 -> 52.
  - Add request-shape assertions for representative probes (`probe-reasoning-effort-low` -> `reasoning.effort == "low"`, `probe-reasoning-summary-auto` -> summary `auto`, `probe-text-format-json-schema`, `probe-tool-choice-named` object, `probe-compat-previous-response-id`, `probe-custom-apply-patch`, `probe-user-512` len 512, `probe-max-tokens-below` `max_output_tokens == -1`) and a fact-mismatch test (`probe-reasoning-effort-high` with server omitting reasoning item -> `FAIL`, detail contains `fact reasoning_present`).
  - Run: `go test ./internal/responses -run Probes` — expected FAIL.

- [ ] **Step 2: Implement the responses probes** in `internal/responses/probe.go`:
  - Add facts field/callback support to `probeCase`, `responsesCapabilityBody`, fact helpers, and the 44 probes from the spec. Tool fixture: `{"type":"function","name":"record","description":"Record the supplied values and return a receipt.","parameters":{...}}` (flat shape). Named tool choice: `{"type":"function","name":"record"}`.
  - Run: `go test ./internal/responses -run Probes` — expected PASS.

- [ ] **Step 3: Extend the cmd test mock** in `internal/cmd/cmd_test.go`:
  - Add a responses branch to `probeCapabilityReject`:
    - `reasoning.effort`: reject unless in `{none, low, high, max, minimal, medium, xhigh, ultra}`; `reasoning.summary` ignored.
    - `text.format.type`: reject unless `text`, `json_object`, or `json_schema`; `text.verbosity` accepted.
    - `tools`: `type:"function"` names validated (non-empty, `<=128`, `^[a-zA-Z0-9_-]+$`, unique); `type:"custom"` accepted only with `name:"apply_patch"`, other names rejected; other `type`s accepted (ignored).
    - `user`: same regex/length rule as chat `user_id`.
    - The 14 `compat_*` probe fields are accepted.
  - In the mock's `/responses` branch, decode the typed request from `jsonWithout(raw, "tool_choice")` (probes send an object; `responses.Request.ToolChoice` is a string) and keep raw for capability decisions. Extend `responsesPayload` (pass raw or capability flags):
    - reasoning item: include `{"type":"reasoning","content":[{"type":"reasoning_text","text":"thinking"}]}` in the JSON output when `reasoning` is absent or `reasoning.effort != "none"`; omit when effort is `"none"`.
    - tools branch (keep closure detection first): if no function tool exists or raw `tool_choice == "none"` -> text payload; otherwise a `function_call` item for the first function tool name (`get_weather` keeps existing args; otherwise `record` with args `{"code":"probe","count":1,"ok":true}`).
  - Update counts: `profile_test.go` 60 -> 104 probes and `"104 probes"`; `compatibility_profile_test.go` total 95 -> 139 (`35 + 104`) and probes 60 -> 104; `compatibility_filter_test.go` probes 60 -> 104.
  - Run: `go test ./internal/cmd` — expected PASS.

- [ ] **Step 4: Verify and commit**
  - Run: `make verify`; `make test` — expected pass.
  - Commit:
    ```bash
    git add internal/responses/probe.go internal/responses/probe_test.go internal/cmd/cmd_test.go internal/cmd/profile_test.go internal/cmd/compatibility_profile_test.go internal/cmd/compatibility_filter_test.go
    git commit -m "feat(probes): add responses capability probes"
    ```

---

### Task 3: Messages capability probes

**Files:**
- Modify: `internal/messages/probe.go`
- Modify: `internal/messages/probe_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Consumes: Task 1/2 mock hooks; existing `probeStopItems`, `probeCase`.
- Produces (in `internal/messages/probe.go`):
  - `probeCase` gains `facts func(*Result) map[string]string`; `Run` sets `res.Exchange.Facts` before `cases.JudgeProbe`.
  - `messagesCapabilityBody(model, prompt string) map[string]any` — `{model, max_tokens: 256, messages:[{role:"user",content:prompt}], thinking:{"type":"disabled"}}`.
  - `messagesReasoningPresent(res *Result) map[string]string` — 2xx guard; true when any `res.Blocks` JSON object has `"type":"thinking"`.
  - `messagesToolCallPresent(res *Result) map[string]string` — 2xx guard; `len(res.ToolCalls) > 0`.
  - Probe cases: the 20 new messages probes exactly per spec §"Messages (10 existing + 20 new = 30)".

**Steps:**

- [ ] **Step 1: Write the failing messages tests** in `internal/messages/probe_test.go`:
  - Update `messagesProbeProfile()` rejected map: `probe-output-config-effort-invalid`, `probe-compat-metadata-user-id-invalid`, `probe-max-tokens-below` (plus existing 5). Facts: `reasoning_present` false on `probe-thinking-disabled`, true on `probe-thinking-enabled`, `probe-thinking-budget-ignored`, `probe-output-config-effort-low/high/max`; `tool_call_present` false on `probe-tool-choice-none`, true on `probe-tool-choice-any` and `probe-tool-choice-named`.
  - Extend `newMessagesProbeServer` for capability rules/payloads (thinking block in `content` when thinking enabled; `tool_use` block when tools exist and tool_choice type != none, text for none).
  - Change `TestMessagesProbesMatchProfile` expected count 10 -> 30.
  - Add request-shape assertions for representative probes (`probe-thinking-enabled`, `probe-thinking-budget-ignored` budget 1, `probe-output-config-effort-high`, `probe-tool-choice-named`, `probe-compat-top-k` 3, `probe-compat-metadata-user-id`/`-invalid`, `probe-max-tokens-below` -1) and a fact-mismatch test (`probe-thinking-enabled` with server returning no thinking block -> `FAIL`, detail contains `fact reasoning_present`).
  - Run: `go test ./internal/messages -run Probes` — expected FAIL.

- [ ] **Step 2: Implement the messages probes** in `internal/messages/probe.go`:
  - Add facts callback support, `messagesCapabilityBody`, fact helpers, and the 20 probes from the spec. Tool fixture: `{"name":"record","description":"Record the supplied values and return a receipt.","input_schema":{...}}`; tool_choice objects: `{type:"none"}`, `{type:"any"}`, `{type:"tool", name:"record"}`, `{type:"auto", disable_parallel_tool_use:true}`.
  - Run: `go test ./internal/messages -run Probes` — expected PASS.

- [ ] **Step 3: Extend the cmd test mock** in `internal/cmd/cmd_test.go`:
  - Add a messages branch to `probeCapabilityReject`:
    - `thinking.type`: accept `enabled`/`disabled`; `budget_tokens` ignored.
    - `output_config.effort`: accept `low`/`high`/`max`, reject anything else.
    - `metadata.user_id`: string matching `^[a-zA-Z0-9_-]+$` and length `<= 512`; other metadata keys ignored.
    - `container`, `mcp_servers`, `service_tier`, `top_k`, `disable_parallel_tool_use`, tool `cache_control` are accepted (ignored).
  - Extend `messagesPayload` (pass raw or capability flags):
    - when `thinking.type == "enabled"`, include a `{"type":"thinking","thinking":"..."}` block in the JSON `content` before the text block (events may stay text-only; probes are non-streamed).
    - tools branch (keep tool_result closure first): if no tools or raw `tool_choice.type == "none"` -> text payload; otherwise `tool_use` block for the first tool name (`get_weather` keeps existing args; otherwise `record` with input `{"code":"probe","count":1,"ok":true}`).
  - Update counts: `profile_test.go` 104 -> 124 probes and `"124 probes"`; `compatibility_profile_test.go` total 139 -> 159 (`35 + 124`) and probes 104 -> 124; `compatibility_filter_test.go` probes 104 -> 124.
  - Run: `go test ./internal/cmd` — expected PASS.

- [ ] **Step 4: Verify and commit**
  - Run: `make verify`; `make test` — expected pass.
  - Commit:
    ```bash
    git add internal/messages/probe.go internal/messages/probe_test.go internal/cmd/cmd_test.go internal/cmd/profile_test.go internal/cmd/compatibility_profile_test.go internal/cmd/compatibility_filter_test.go
    git commit -m "feat(probes): add messages capability probes"
    ```

---

### Task 4: `--profile` model-name warning

**Files:**
- Modify: `internal/cmd/compatibility.go:91-105` (inside the format/model reporting loop)
- Modify: `internal/cmd/compatibility_profile_test.go`

**Interfaces:**
- Consumes: `profile.Profile.Model`, configured model `m`.
- Produces: warning line `warning: profile model <profile-model> does not match configured model <model>` printed to the text output (`out`) for each mismatched model; exit code and probe judgment unchanged.

**Steps:**

- [ ] **Step 1: Write the failing test** `TestCompatibilityProfileModelWarning` in `internal/cmd/compatibility_profile_test.go`:
  - Generate a reviewed profile with `writeConfig` (model `m1`); create a supplier config with `writeModelsConfig(t, t.TempDir(), server.URL, "supplier-deploy")`; run `compatibility --profile <profile>` with the supplier config.
  - Assert exit code 0, output contains `warning: profile model m1 does not match configured model supplier-deploy`, and probe cases still PASS.
  - Also assert in `TestCompatibilityProfileMatch` that the matching run contains no `warning: profile model` line.
  - Run: `go test ./internal/cmd -run TestCompatibilityProfileModelWarning` — expected FAIL (warning missing).

- [ ] **Step 2: Implement the warning** in `internal/cmd/compatibility.go`:
  - In the model loop, after the `base_url` header (or after the `profile:` header line), add:
    ```go
    if prof != nil && prof.Model != m {
        fmt.Fprintf(out, "warning: profile model %s does not match configured model %s\n", prof.Model, m)
    }
    ```
  - Run: `go test ./internal/cmd` — expected PASS.

- [ ] **Step 3: Verify and commit**
  - Run: `make verify`; `make test` — expected pass.
  - Commit:
    ```bash
    git add internal/cmd/compatibility.go internal/cmd/compatibility_profile_test.go
    git commit -m "feat(compat): warn on profile model mismatch instead of failing"
    ```

---

### Task 5: Documentation updates

**Files:**
- Modify: `README.md` (compatibility cost row ~line 14; probe matrix section ~lines 188-243; profile examples)
- Modify: `docs/design.md` (~lines 81-122, 640)
- Modify: `.claude/skills/llm-api-test/SKILL.md` (compatibility row ~line 29, compatibility commands ~line 116, probe matrix section ~lines 130-147)

**Interfaces:** none (docs only).

**Steps:**

- [ ] **Step 1: Update README.md**
  - Compatibility row: probes 31 -> 124 ("124 opt-in probes: 31 sampling boundaries + 93 capability probes; chat 42 / responses 52 / messages 30").
  - Probe matrix section: retitle to cover sampling + capability probes; list the domains (thinking/effort, tool choice/schema/strict/custom/built-in, structured output/decoding, protocol compat fields, user/penalty bounds), facts (`logprobs_present`, `reasoning_present`, `tool_call_present`), the chat `probe-max-completion-tokens-0` rename and `probe-max-tokens-field-*` IDs; update the example YAML if needed.
  - Add one line that `compatibility --profile` warns when `profile.model` differs from the configured model name (supplier deployment names often differ).
  - State profile generation now runs 124 tiny probes (~2-3 minutes; still cheap).
- [ ] **Step 2: Update docs/design.md**
  - Update "31 fixed parameter probes (chat 13, responses 8, messages 10)" to 124 probes (chat 42, responses 52, messages 30): 31 sampling-boundary + 93 capability probes; intents line 92; facts note (add `reasoning_present`, `tool_call_present`); mention `compatibility --profile` model-mismatch warning.
  - Update tests summary line (~640) counts.
- [ ] **Step 3: Update SKILL.md**
  - Compatibility row and `list` comment: 124 probes (chat 42 / responses 52 / messages 30); capability probe description; model warning note in probe-matrix flow; note supplier deployment model names can differ (warning is expected).
- [ ] **Step 4: Verify and commit**
  - Run: `make verify`; `make test` — expected pass (docs untouched by Go tests).
  - Commit:
    ```bash
    git add README.md docs/design.md .claude/skills/llm-api-test/SKILL.md
    git commit -m "docs: document capability probes and profile model warning"
    ```

---

### Task 6: Regenerate the DeepSeek baseline profile and evidence

**Files:**
- Modify: `profiles/deepseek-flash.yaml`
- Modify: `baselines/deepseek-flash/compat-chat-profile.json`
- Modify: `baselines/deepseek-flash/compat-responses-profile.json`
- Modify: `baselines/deepseek-flash/compat-messages-profile.json`
- Modify: `baselines/deepseek-flash/README.md`
- Modify: `baselines/deepseek-flash/official-contract.md`

**Interfaces:** real DeepSeek official configs in `upstream.config/` (gitignored, keys never printed): `config.deepseek.yaml` for chat/responses, `config.deepseek.anthropic.yaml` for messages.

**Steps:**

- [ ] **Step 1: Build and generate per-format profiles**
  - `make build`
  - Run:
    ```bash
    ./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format chat -o /tmp/ds.chat.yaml
    ./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format responses -o /tmp/ds.responses.yaml
    ./llm-api-test profile -c upstream.config/config.deepseek.anthropic.yaml --api-format messages -o /tmp/ds.messages.yaml
    ```
  - If any probe returns `inconclusive/unexpected`, adjust only that probe's request shape or drop its fact (per spec Risks) rather than loosening the framework; re-run that format.
- [ ] **Step 2: Merge into `profiles/deepseek-flash.yaml`**
  - Merge the three `probes` maps (same script pattern as PR #29), keep `version: 1`, `model: deepseek-flash`, `source: baseline-snapshot`, set `generated` to the latest timestamp, `reviewed` to today's date, update `review_note` to mention 124 probes across three official surfaces.
  - Verify count: `python3 -c 'import yaml; p=yaml.safe_load(open("profiles/deepseek-flash.yaml")); print(len(p["probes"]))'` -> `124`.
- [ ] **Step 3: Self-check and refresh evidence**
  - Run:
    ```bash
    ./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format chat --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-chat-profile.json
    ./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format responses --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-responses-profile.json
    ./llm-api-test compatibility -c upstream.config/config.deepseek.anthropic.yaml --api-format messages --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-messages-profile.json
    ```
  - Verify all probe cases are PASS in the JSON (chat exit code may be 1 because of the known `chat:invalid-param` FAIL; probe verdicts must still all be PASS).
  - Inspect the new baseline outcomes/facts and record notable ones in `baselines/deepseek-flash/README.md` (e.g. tool schema boundaries, compat-field acceptance, max_tokens -1 results, thinking facts) and in `official-contract.md` §9/§10 (mark covered gaps; add doc-vs-baseline findings observed).
  - Update `baselines/deepseek-flash/README.md`: profile probe count 124, new domains, artifact notes; keep reproduction commands accurate.
- [ ] **Step 4: Verify and commit**
  - Run: `make verify`; `go test -count=1 ./...` — expected pass.
  - Commit:
    ```bash
    git add profiles/deepseek-flash.yaml baselines/deepseek-flash
    git commit -m "docs(baseline): regenerate deepseek-flash profile with capability probes"
    ```

---

### Task 7: Final branch checks (after all tasks)

- [ ] **Step 1: Full verification** — `make verify` and `go test -count=1 ./...` both green.
- [ ] **Step 2: PR base** — check `gh pr view 29 --repo suanova/llm-api-test --json state`; if merged, `git fetch upstream --prune` and rebase `feat/capability-probes` onto `upstream/main`; otherwise note the dependency for the PR.
- [ ] **Step 3:** Hand off to finishing-a-development-branch (user choice of push/PR).
