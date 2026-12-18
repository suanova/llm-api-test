# Model Parameter Probe Completion Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add 31 model-parameter probes (chat 13 / responses 7 / messages 11, incl. one rename) to the compatibility probe matrix and regenerate the DeepSeek official baseline profile/evidence.

**Architecture:** Extend each format's existing `probeCases` list with raw-JSON probes reusing `probeCase`, profile YAML v1, `JudgeProbe`, and the existing `reasoning_present` / `tool_call_present` facts. Extend the per-format probe test servers and the `cmd` mock to accept/reject the same parameter shapes, then regenerate the reviewed official profile and baseline artifacts.

**Tech Stack:** Go 1.26, `gopkg.in/yaml.v3`, existing probe/profile/command test harness.

**Spec:** `docs/superpowers/specs/2026-12-18-model-param-probes-design.md`

## Global Constraints

- Code comments and commit messages must be English.
- Run `make verify` and `go test -count=1 ./...` before code commits.
- Commit messages end with `Co-Authored-By: Claude Code <noreply@anthropic.com>`.
- Probe IDs, request shapes and facts must match the spec inventory exactly. Final counts: chat 69, responses 75, messages 50, total **194** probes (35 default + 194 probes = 229 cases with a full profile).
- No new CLI flags, profile schema changes, or new facts.
- Never print API keys from `upstream.config/*.yaml`.

## Review Focus

- `stream: "invalid"` is a non-boolean value: typed decode into the request struct would crash the mock tests. Every format's mock must reject a non-boolean `stream` at the raw-JSON level before typed decode; the profile mock (`cmd_test.go`) must handle all three formats.
- Chat reasoning-history probes must end with a `role: tool` message (the spike showed a trailing user turn returns 200 even without `reasoning_content`). Shape tests must assert the last message is `tool` and the missing variant omits `reasoning_content`.
- Messages temperature boundary changed from [0,1] to [0,2]: both the package mock and the cmd mock must accept 2 and reject 2.1, and the renamed 1.1 probe must keep its own ID (`messages:probe-temperature-1-1`).
- Old `messages:probe-temperature-above` ID is reused for 2.1: fixture maps and shape tests must not leave it pointing at 1.1, and no test may still assert the old accepted outcome for that ID.
- Merging three per-format profile snapshots must not produce a partial profile: verify 194 unique probe IDs, per-format counts 69/75/50, and full self-check PASS before committing the reviewed profile.

---

### Task 1: Chat model-parameter probes and shared mock handling

**Files:**
- Modify: `internal/chat/probe.go`
- Modify: `internal/chat/probe_test.go`
- Modify: `internal/chat/cases_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Produces: 13 new probe IDs under `chat:` (listed below); `reasoning_present` fact on effort/default/thinking probes; outcome-only history/stream/stop/top_p/max-token probes.
- Consumes: existing `chatCapabilityBody`, `chatReasoningPresent`, `chatToolCallPresent`, `chatRecordTool`, `capWith`, `both`, `off` helpers.

- [ ] **Step 1: Add 13 chat probes in `internal/chat/probe.go`**

Insert in this order so `cases_test.go` matches the slice order:
1. after `probe-reasoning-effort-minimal`: `probe-reasoning-effort-medium`, `probe-reasoning-effort-xhigh`, `probe-reasoning-effort-ultra` — `capWith(chatProbePrompt, ...)` setting `reasoning_effort` to the value; facts `chatReasoningPresent`.
2. after `probe-thinking-enabled`: `probe-thinking-default` — `capWith(chatProbePrompt, func(b map[string]any) {})` (no thinking/reasoning field); facts `chatReasoningPresent`.
3. after `probe-tool-thinking`: `probe-reasoning-history-tools`, `probe-reasoning-history-tools-missing`, `probe-reasoning-history-no-tools`:
   - tools variant messages: user `"Call the record tool with code=probe, count=1, ok=true."`; assistant `content: "Calling record."`, `reasoning_content` (only in the non-missing variant) `"The user wants the record tool called with code=probe, count=1, ok=true."`, `tool_calls: [{"id":"call_probe_1","type":"function","function":{"name":"record","arguments":"{\"code\":\"probe\",\"count\":1,\"ok\":true}"}}]`; tool message `{"role":"tool","tool_call_id":"call_probe_1","content":"{\"receipt\":\"R1\"}"}`. Body: `thinking: {"type":"enabled"}`, `reasoning_effort: "high"`, `max_tokens: 256`, `tools: [chatRecordTool("record")]`, no `tool_choice`.
   - no-tools variant messages: user `"Reply with exactly: OK"`; assistant `content: "OK"`, `reasoning_content: "I will reply OK."`; user `"Reply with exactly: OK"`. Body: `thinking: {"type":"enabled"}`, `max_tokens: 256`, no tools.
   - all three facts `nil` (outcome-only).
4. after `probe-top_p-above`: `probe-top_p-0.5` — `with("top_p", 0.5)`.
5. after `probe-stop-17`: `probe-stop-string` — `with("stop", "STOP")`.
6. after `probe-max-completion-tokens-0`: `probe-stream-options-without-stream` — base body + `stream_options: {"include_usage": true}` (stream unset); `probe-stream-invalid` — base body + `stream: "invalid"`. Outcome-only.
7. after `probe-max-tokens-field-below`: `probe-max-tokens-upper` (`max_tokens: 393216`), `probe-max-tokens-over` (`max_tokens: 393217`) — `capWith(chatProbePrompt, both(off, ...))`, outcome-only.

- [ ] **Step 2: Update `internal/chat/probe_test.go`**

- `newChatProbeServer`:
  - reject `max_tokens > 393216` (param `max_tokens`);
  - reject non-boolean `stream` (param `stream`), and `stream_options` present when `stream` is not `true` (param `stream_options`);
  - reject when `tools` present, `thinking.type == "enabled"` (or non-none `reasoning_effort`), last message role is `tool`, and an assistant message with `tool_calls` lacks non-empty `reasoning_content` (param `reasoning_content`);
  - reasoning presence: explicit `reasoning_effort: "none"` or `thinking.type: "disabled"` → false; otherwise (explicit effort/thinking enabled or absent fields) → true, so `probe-thinking-default` returns `reasoning_content`.
- `chatProbeProfile`:
  - rejected adds: `chat:probe-reasoning-history-tools-missing`, `chat:probe-max-tokens-over`, `chat:probe-stream-options-without-stream`, `chat:probe-stream-invalid`;
  - facts adds: `probe-reasoning-effort-medium/xhigh/ultra` and `probe-thinking-default` → `{"reasoning_present": "true"}`.
- `TestChatProbesMatchProfile` count 56 → 69.
- `TestChatProbeRequestShapes` add checks for all 13 new probes (values, history roles/fields, no `reasoning_content` key in missing variant, absence of `thinking`/`reasoning_effort` in default probe).
- `TestChatProbeObservationOnly` can keep using existing temperature probes.

- [ ] **Step 3: Update `internal/chat/cases_test.go`**

Add the 13 IDs to `TestFormat`'s `want` list in the exact order placed in Step 1.

- [ ] **Step 4: Extend `internal/cmd/cmd_test.go` mock and counts**

- Add a raw helper `probeStreamReject(raw)` rejecting a non-boolean `stream` (call before range/capability checks in the mock handler so typed decode never sees a string).
- `probeRangeReject`: for `/chat/completions` reject `max_tokens > 393216`.
- `chatCapabilityReject`: reject `stream_options` without `stream: true`; reject tools + explicit thinking-on + last message `tool` + assistant `tool_calls` missing non-empty `reasoning_content`.
- Update chat reasoning detection (`probeChatReasoningOn`) so absent thinking/reasoning fields count as reasoning-on (provider default), keeping explicit `none`/`disabled` false — `chat:probe-thinking-default` must record `reasoning_present: true`; verify default chat compat cases still pass.
- `chatPayload`: history probes end with a tool message and tools → returns the tool-result receipt payload; present/no-tools → text payload; missing → rejected earlier.
- Counts: `profile_test.go` 163 → 176 (`"176 probes"`); `compatibility_profile_test.go` total 198 → 211 (`35 + 176`), probes 163 → 176; `compatibility_filter_test.go` 163 → 176, `kept["chat"]` 67 → 80. Add `profile_test` checks for `chat:probe-max-tokens-upper` accepted/200 and `chat:probe-reasoning-history-tools-missing` rejected/400.

- [ ] **Step 5: Run tests and commit**

Run: `go test ./internal/chat -run Probes` — expected PASS (69 probes).
Run: `go test ./internal/cmd` — expected PASS.
Run: `make verify`; `make test` — expected PASS.
Commit: `feat(probes): add chat model-parameter probes`.

---

### Task 2: Responses model-parameter probes

**Files:**
- Modify: `internal/responses/probe.go`
- Modify: `internal/responses/probe_test.go`
- Modify: `internal/responses/cases_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Produces: 7 new `responses:` probe IDs; facts `reasoning_present` / `tool_call_present`.
- Consumes: `responsesCapabilityBody`, `responsesReasoningPresent`, `responsesToolCallPresent`, `responsesRecordTool`, `capWith`.

- [ ] **Step 1: Add 7 responses probes in `internal/responses/probe.go`**

Insert in this order:
1. after `probe-reasoning-effort-max` (before `probe-reasoning-effort-invalid`): `probe-reasoning-effort-minimal`, `probe-reasoning-effort-medium`, `probe-reasoning-effort-xhigh`, `probe-reasoning-effort-ultra` — `capWith(responsesProbePrompt, ...)` setting `reasoning: {"effort": value}`; facts `responsesReasoningPresent`.
2. after `probe-tool-choice-named`: `probe-tool-thinking-required` — `capWith(responsesToolPrompt, ...)` with `reasoning: {"effort": "high"}`, `tools: [responsesRecordTool("record")]`, `tool_choice: "required"`; facts `responsesToolCallPresent`.
3. after `probe-top_p-above`: `probe-top_p-0.5` — `with("top_p", 0.5)`.
4. after `probe-top_p-0.5`: `probe-stream-invalid` — `with("stream", "invalid")`.

- [ ] **Step 2: Update `internal/responses/probe_test.go`**

- Mock server: reject non-boolean `stream` (param `stream`); `responsesProbeReasoningEfforts` already includes `minimal/medium/xhigh/ultra` — verify effort probes return reasoning; tool-thinking-required returns a `function_call`.
- `responsesProbeProfile`: rejected adds `responses:probe-stream-invalid`; facts add the 4 effort probes → `{"reasoning_present":"true"}` and `probe-tool-thinking-required` → `{"tool_call_present":"true"}`.
- `TestResponsesProbesMatchProfile` count 68 → 75.
- `TestResponsesProbeRequestShapes` add checks for all 7 probes (`reasoning.effort`, `tool_choice`, `reasoning.effort=high`, `top_p=0.5`, `stream=="invalid"`).

- [ ] **Step 3: Update `internal/responses/cases_test.go`**

Add the 7 IDs to `TestFormat`'s `want` list in the exact order placed in Step 1.

- [ ] **Step 4: Extend `internal/cmd/cmd_test.go` mock and counts**

- `responsesCapabilityReject`/payload: `probeResponsesReasoningOn` already returns true for non-none efforts; `probe-stream-invalid` is rejected by the raw `probeStreamReject` helper from Task 1; verify tool-thinking-required returns a `function_call` output with `tool_call_present: true`.
- Counts: `profile_test.go` 176 → 183 (`"183 probes"`); `compatibility_profile_test.go` total 211 → 218 (`35 + 183`), probes 176 → 183; `compatibility_filter_test.go` 176 → 183 (`kept["chat"]` stays 80). Add a `profile_test` check for `responses:probe-stream-invalid` rejected/400.

- [ ] **Step 5: Run tests and commit**

Run: `go test ./internal/responses -run Probes` — expected PASS (75 probes).
Run: `go test ./internal/cmd` — expected PASS.
Run: `make verify`; `make test` — expected PASS.
Commit: `feat(probes): add responses model-parameter probes`.

---

### Task 3: Messages model-parameter probes

**Files:**
- Modify: `internal/messages/probe.go`
- Modify: `internal/messages/probe_test.go`
- Modify: `internal/messages/cases_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Produces: 11 new `messages:` probe IDs plus the rename `probe-temperature-above` → `probe-temperature-1-1` (new `probe-temperature-above` is 2.1); facts `reasoning_present` / `tool_call_present`.
- Consumes: `messagesCapabilityBody`, `messagesReasoningPresent`, `messagesToolCallPresent`, `messagesRecordTool`, `capWith`, `thinkingEnabled`.

- [ ] **Step 1: Update messages probes in `internal/messages/probe.go`**

Insert/rename in this order:
1. temperature group result order: `probe-temperature-0`, `probe-temperature-1`, `probe-temperature-below`, `probe-temperature-1-1` (renamed old 1.1 probe, same body `with("temperature", 1.1)`), `probe-temperature-2` (`with("temperature", 2)`), `probe-temperature-above` (`with("temperature", 2.1)`).
2. after `probe-top_p-above`: `probe-top_p-0.5` (`with("top_p", 0.5)`).
3. after `probe-stop-17`: `probe-stop-1` (`with("stop_sequences", []any{"STOP"})`).
4. after `probe-max-tokens-below`: `probe-stream-invalid` (`with("stream", "invalid")`).
5. thinking/effort group:
   - after `probe-thinking-enabled`: `probe-thinking-default` — `capWith(messagesProbePrompt, func(b map[string]any) { delete(b, "thinking") })`; facts `messagesReasoningPresent`.
   - after `probe-output-config-effort-max` (before `-invalid`): `probe-output-config-effort-minimal`, `probe-output-config-effort-medium`, `probe-output-config-effort-xhigh`, `probe-output-config-effort-ultra` — `capWith(messagesProbePrompt, ...)` with `thinkingEnabled` + `output_config: {"effort": value}`; facts `messagesReasoningPresent`.
6. after `probe-tool-cache-control`: `probe-tool-thinking-any` — `capWith(messagesToolPrompt, ...)` with `thinkingEnabled`, `tools: [messagesRecordTool("record")]`, `tool_choice: {"type": "any"}`; facts `messagesToolCallPresent`.

- [ ] **Step 2: Update `internal/messages/probe_test.go`**

- Mock server: temperature upper bound 1 → 2; reject non-boolean `stream`; `output_config.effort` valid set expands to `low/high/max/minimal/medium/xhigh/ultra`; thinking presence: explicit `enabled` → true, explicit `disabled` → false, absent → true (provider default) so `probe-thinking-default` emits a thinking block; tool probes return `tool_use` when tools present and `tool_choice.type != "none"` (already true for `any`).
- `messagesProbeProfile`: rejected: `probe-temperature-above` (2.1), `probe-output-config-effort-invalid`, `probe-stream-invalid`; facts add `probe-thinking-default`, 4 effort mapping probes → `reasoning_present: "true"`, `probe-tool-thinking-any` → `tool_call_present: "true"`.
- `TestMessagesProbesMatchProfile` count 39 → 50.
- `TestMessagesProbeRequestShapes`: update old `probe-temperature-above` assertion 1.1 → 2.1; add checks for `probe-temperature-1-1` (1.1), `probe-temperature-2` (2), effort mapping values, `probe-thinking-default` (no `thinking` key), `probe-tool-thinking-any` (thinking enabled, `tool_choice.type == "any"`), `probe-top_p-0.5`, `probe-stop-1` (one item), `probe-stream-invalid` (`stream == "invalid"`); assert `probe-temperature-1-1` exists and its body is 1.1.

- [ ] **Step 3: Update `internal/messages/cases_test.go`**

Replace old `probe-temperature-above` position with the 6 temperature IDs in order, and add the other 7 IDs in the exact order placed in Step 1.

- [ ] **Step 4: Extend `internal/cmd/cmd_test.go` mock and counts**

- `probeRangeReject`: messages temperature upper bound 1.0 → 2.0.
- `messagesCapabilityReject`: accept `minimal/medium/xhigh/ultra` in `output_config.effort` (use `probeReasoningSet`); keep rejecting `invalid_effort`.
- `messagesPayload`: `thinkingOn` default true when `thinking` absent (provider default), false only when `type == "disabled"`; verify existing default messages cases still pass (if a default case expects no thinking block, scope default-on to capability bodies with `max_tokens == 256`).
- `probeStreamReject` (from Task 1) handles `messages:probe-stream-invalid` before typed decode.
- Counts: `profile_test.go` 183 → 194 (`"194 probes"`); `compatibility_profile_test.go` total 218 → 229 (`35 + 194`), probes 183 → 194; `compatibility_filter_test.go` 183 → 194 (`kept["chat"]` stays 80). Add `profile_test` checks for `messages:probe-temperature-2` accepted/200, `messages:probe-temperature-above` rejected/400, `messages:probe-thinking-default` accepted/200 with `reasoning_present: true`, and `messages:probe-tool-thinking-any` with `tool_call_present: true`.

- [ ] **Step 5: Run tests and commit**

Run: `go test ./internal/messages -run Probes` — expected PASS (50 probes).
Run: `go test ./internal/cmd` — expected PASS.
Run: `make verify`; `make test` — expected PASS.
Commit: `feat(probes): add messages model-parameter probes`.

---

### Task 4: Documentation updates

**Files:**
- Modify: `README.md`
- Modify: `docs/design.md`
- Modify: `.claude/skills/llm-api-test/SKILL.md`

**Interfaces:**
- Consumes: final probe counts and inventory from Tasks 1–3.

- [ ] **Step 1: README.md** — update compatibility row and probe sections: 194 probes (chat 69 / responses 75 / messages 50; 44 sampling-boundary + 111 capability + 39 vision), add model-parameter additions to the probe matrix table (effort mapping values minimal/medium/xhigh/ultra, default thinking, thinking+forced tool, chat reasoning history passback, messages temperature [0,2] with 1.1 accepted quirk, top_p 0.5, single stop, stream_options/stream validation, chat max_tokens 393216/393217), note profile generation runs 194 probes.
- [ ] **Step 2: docs/design.md** — update probe counts (lines around 95/115) and probe matrix description with the same additions.
- [ ] **Step 3: SKILL.md** — update compatibility row, `list` comment and probe matrix paragraph counts (35 default + 194 probes) and describe the added parameter checks/facts unchanged (`reasoning_present`, `tool_call_present`).
- [ ] **Step 4: Verify and commit** — `make verify`; `make test`; commit `docs: document model parameter probes`.

---

### Task 5: Regenerate DeepSeek baseline profile, evidence and baseline docs

**Files:**
- Modify: `profiles/deepseek-flash.yaml`
- Modify: `baselines/deepseek-flash/compat-chat-profile.json`
- Modify: `baselines/deepseek-flash/compat-responses-profile.json`
- Modify: `baselines/deepseek-flash/compat-messages-profile.json`
- Modify: `baselines/deepseek-flash/README.md`
- Modify: `baselines/deepseek-flash/official-contract.md`

**Interfaces:**
- Consumes: built binary with 194 probes; gitignored `upstream.config/config.deepseek.yaml` and `upstream.config/config.deepseek.anthropic.yaml` (never print keys).

- [ ] **Step 1: Generate per-format snapshots** against DeepSeek official:

```bash
make build
./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format chat -o /tmp/mp.chat.yaml
./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format responses -o /tmp/mp.responses.yaml
./llm-api-test profile -c upstream.config/config.deepseek.anthropic.yaml --api-format messages -o /tmp/mp.messages.yaml
```

Expected probe counts: chat 69, responses 75, messages 50. Apply the baseline validation policy from the spec:
- documented-supported positives (effort mappings, default thinking, thinking+forced tool, top_p 0.5, stop single, max_tokens 393216, messages temperature 2, history present/no-tools) must be accepted with the expected facts; a 4xx here is a shape bug — inspect and fix before proceeding;
- expected-rejected probes (history tools missing reasoning_content, stream_options without stream, stream invalid, messages temperature 2.1, max_tokens 393217) should be rejected; if official differs, record official outcome and note it in findings.

- [ ] **Step 2: Merge into `profiles/deepseek-flash.yaml`**

Merge the three `probes` maps (all 194 unique IDs), update `generated` (UTC, `YYYY-MM-DDTHH:MM:SSZ`), set `reviewed: '2026-12-18'`, and update `review_note` to `'reviewed 2026-12-18: 194 probes (44 sampling-boundary + 111 capability + 39 vision) from DeepSeek official https://api.deepseek.com (chat, responses) and https://api.deepseek.com/anthropic (messages)'`. Verify counts: 194 total, chat 69 / responses 75 / messages 50; accepted/rejected counts read from the merged file.

- [ ] **Step 3: Self-check all probes** (writes refreshed evidence):

```bash
./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format chat --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-chat-profile.json
./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format responses --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-responses-profile.json
./llm-api-test compatibility -c upstream.config/config.deepseek.anthropic.yaml --api-format messages --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-messages-profile.json
```

Expected: every probe PASS (69/75/50), only the known default `chat:invalid-param` FAIL.

- [ ] **Step 4: Update `baselines/deepseek-flash/README.md`** — counts (194 probes: chat 69 + responses 75 + messages 50; 44 sampling-boundary + 111 capability + 39 vision; accepted/rejected counts; reviewed date), tool provenance (latest code commit hash via `git rev-parse --short HEAD`), results for the new parameter probes (effort mapping values, default thinking, reasoning history 400/200 behavior, messages temperature 2/2.1, top_p 0.5, single stop, stream_options/stream validation, max_tokens 393216/393217), findings (including any observed doc-vs-baseline nuances such as `ultra` mapping and the chat trailing-user-turn 200 observation).
- [ ] **Step 5: Update `baselines/deepseek-flash/official-contract.md`** — update “我们现状” coverage rows in §2–§6 for the closed gaps (effort mappings, default thinking, thinking+tool, chat reasoning history, stop single, stream checks, max_tokens upper, messages temperature 2/2.1, top_p 0.5), §9 coverage counts 194 and remaining gaps, §10 findings for the new observed outcomes.
- [ ] **Step 6: Verify and commit** — `make verify`; `go test -count=1 ./...`; commit `docs(baseline): regenerate deepseek-flash profile with model parameter probes`.

---

### Task 6: Final branch checks

- [ ] **Step 1: Full verification** — `make verify` and `go test -count=1 ./...` green; `git diff --check` clean; profile has 194 probes; baseline self-check artifacts show all probes matched (only known `chat:invalid-param` FAIL).
- [ ] **Step 2: Report** — summarize changes and test results for the whole-branch review.
