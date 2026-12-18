# Model parameter probe completion design

Date: 2026-12-18
Status: draft for review

## Context and intent

The compatibility probe matrix (163 probes across chat / responses / messages)
covers sampling boundaries, capability parameters and vision. Comparing the
official DeepSeek parameter contract (`baselines/deepseek-flash/official-contract.md`
§2–§6, sourced from the frozen 2026-09-24 docs) and the reference package's
`official/官方详细测试口径.md` shows a remaining set of **model parameter**
gaps: documented parameter values, defaults and boundaries that are not in the
profile yet. These are the parameter-level behaviours a supplier of
`deepseek-flash` must match; the baseline profile is what admission runs.

Scope agreed with the user: **A + B** from the gap review, dropping C
(model-name mapping, unsupported content blocks, responses item/call_id
pairing, output semantic assertions) — those are model input limitations or
protocol-structure details, not model parameters, and were judged not
admission-relevant.

- **A — thinking / reasoning parameters**
  - effort compatibility mapping values (`minimal`/`medium`/`xhigh`/`ultra`)
    across all three protocols (`SRC-006`: minimal→low, medium/xhigh→high,
    ultra→max);
  - default thinking (no thinking/reasoning field → reasoning present) for
    chat and messages (responses already has `probe-reasoning-default`);
  - thinking + forced tool (chat already has `chat:probe-tool-thinking` with
    `tool_choice: required`; add the responses/messages analogues);
  - chat reasoning history passback rule (`SRC-006`): with tools, historical
    `reasoning_content` must be passed back (missing → 400); without tools it
    is ignored.
- **B — sampling / protocol parameter boundaries**
  - messages `temperature` range `[0, 2]`: add `2` (accepted) and `2.1`
    (rejected); rename the old 1.1 probe so names match the real boundary;
  - `top_p: 0.5` on all three protocols (thinking-mode range 0.95–1.0 clamps
    below 0.95);
  - single-element stop: chat `stop` string, messages `stop_sequences` one
    item;
  - `stream_options` without `stream: true` → reject (chat);
    invalid `stream` value → reject (all three protocols);
  - chat `max_tokens` upper boundary: 393216 accepted, 393217 rejected.

## Goals

- Add the 31 new probes below to the per-format probe lists; grow the matrix
  from 163 to **194** probes (chat 69 / responses 75 / messages 50).
- Reuse the existing `probeCase` → profile YAML v1 → `JudgeProbe` flow and
  facts (`reasoning_present`, `tool_call_present`); no new facts, no profile
  schema or CLI changes.
- Regenerate the DeepSeek official baseline profile (194 probes) and
  `compat-*-profile.json` evidence; update baseline docs / README / SKILL /
  design docs with the new counts and observed results.

## Non-goals

- Model-name mapping (`claude-*` aliases, unknown-model fallback), unsupported
  content block types, responses input item / `call_id` pairing, JSON
  validity/escaping or truncation terminal-state semantic assertions (the
  rejected C group).
- Responses reasoning-item and messages thinking-block multi-turn history
  forms: the frozen contract documents the reasoning_content passback rule
  for chat only; the other protocols' history-item shapes are input-structure
  work, not this parameter slice.
- Beta endpoints / Files API / prefix completion / FIM / external URL vision.
- Throughput / soak baseline runs.
- New CLI options, new facts, or semantic assertions beyond the existing
  `reasoning_present` / `tool_call_present`.

## Approaches considered

- **A (chosen): extend the existing per-format probe lists.** Every gap item
  is an accept/reject parameter probe with the existing facts; fits the
  profile/baseline comparison model directly, costs no new surface, and keeps
  supplier admission as one `compatibility --profile` run.
- **B (rejected): default compatibility functional cases.** Would hardcode
  model-specific expectations into the 35 default cases and fork from the
  profile comparison model; the reference package itself treats most of these
  as probes/observations.
- **C (rejected): separate parameter subcommand.** No need for a new command
  for a probe slice.

## Decisions

### Spike against official DeepSeek (2026-12-18)

All shapes below were verified with small live requests to the official
endpoints before writing this design:

| Probe family | Observed |
|---|---|
| effort `minimal`/`medium`/`xhigh`/`ultra` (chat/responses/messages) | accepted 200, reasoning present (responses reasoning item / messages thinking block) |
| default thinking (chat/messages, no thinking field) | accepted 200, reasoning present |
| thinking + forced tool (responses `tool_choice: required`, messages `tool_choice: {"type":"any"}`) | accepted 200, tool call present |
| chat history: tools + assistant `tool_calls` + `reasoning_content` present, last message tool result | accepted 200 |
| chat history: same but `reasoning_content` missing | rejected 400 `The reasoning_content in the thinking mode must be passed back to the API.` |
| chat history: no tools, assistant `reasoning_content` present | accepted 200 (ignored) |
| chat history: tools + missing reasoning + trailing user turn | accepted 200 (rule not enforced on that shape; probes use the tool-result continuation shape) |
| messages `temperature: 2` / `2.1` | accepted 200 / rejected 400 `valid range of temperature is [0, 2]` |
| `top_p: 0.5` (all three protocols) | accepted 200 |
| chat `stop` string / messages `stop_sequences` one item | accepted 200 |
| chat `stream_options: {include_usage: true}` with stream unset | rejected 400 `stream_options should be set along with stream = true` |
| `stream: "invalid"` (all three protocols) | rejected 422 type deserialize error |
| chat `max_tokens: 393216` / `393217` | accepted 200 / rejected 400 `valid range of max_tokens is [1, 393216]` |

Baseline validation policy (below) still governs the real profile run; the
spike only fixes probe shape and expected outcome direction.

### Probe inventory

New totals: chat 13, responses 7, messages 11 = **31 new probes** (one
messages probe is a rename, not a new count); matrix grows from 163 to
**194** (chat 69 / responses 75 / messages 50).

#### Chat (13 new)

| Probe | Request | Facts / expected |
|---|---|---|
| `chat:probe-reasoning-effort-medium` | capability body, `reasoning_effort: "medium"` | `reasoning_present` (true) |
| `chat:probe-reasoning-effort-xhigh` | `reasoning_effort: "xhigh"` | `reasoning_present` (true) |
| `chat:probe-reasoning-effort-ultra` | `reasoning_effort: "ultra"` | `reasoning_present` (true) |
| `chat:probe-thinking-default` | capability body, no thinking/reasoning field | `reasoning_present` (true) |
| `chat:probe-reasoning-history-tools` | tools + `thinking.enabled` + `reasoning_effort: high`; messages: user, assistant (`reasoning_content` + `tool_calls` for `record`), tool result (last) | accepted (outcome only) |
| `chat:probe-reasoning-history-tools-missing` | same but assistant message omits `reasoning_content` | rejected 400 (outcome only) |
| `chat:probe-reasoning-history-no-tools` | multi-turn with assistant `reasoning_content`, no tools, `thinking.enabled` | accepted (outcome only) |
| `chat:probe-top_p-0.5` | base body, `top_p: 0.5` | accepted |
| `chat:probe-stop-string` | base body, `stop: "STOP"` | accepted |
| `chat:probe-stream-options-without-stream` | base body, `stream_options: {"include_usage": true}`, stream unset | rejected 400 |
| `chat:probe-stream-invalid` | base body, `stream: "invalid"` | rejected 422 |
| `chat:probe-max-tokens-upper` | capability body, thinking off, `max_tokens: 393216` | accepted |
| `chat:probe-max-tokens-over` | capability body, thinking off, `max_tokens: 393217` | rejected 400 |

Existing `chat:probe-tool-thinking` already covers thinking + forced tool for
chat.

#### Responses (7 new)

| Probe | Request | Facts / expected |
|---|---|---|
| `responses:probe-reasoning-effort-minimal` | capability body, `reasoning: {"effort": "minimal"}` | `reasoning_present` (true) |
| `responses:probe-reasoning-effort-medium` | `reasoning: {"effort": "medium"}` | `reasoning_present` (true) |
| `responses:probe-reasoning-effort-xhigh` | `reasoning: {"effort": "xhigh"}` | `reasoning_present` (true) |
| `responses:probe-reasoning-effort-ultra` | `reasoning: {"effort": "ultra"}` | `reasoning_present` (true) |
| `responses:probe-tool-thinking-required` | capability body, `reasoning: {"effort": "high"}`, tools `[record]`, `tool_choice: "required"` | `tool_call_present` (true) |
| `responses:probe-top_p-0.5` | base body, `top_p: 0.5` | accepted |
| `responses:probe-stream-invalid` | base body, `stream: "invalid"` | rejected 422 |

Existing `responses:probe-reasoning-default` already covers default thinking;
`responses:probe-compat-stream-options` already covers the ignored
`stream_options` field (accepted).

#### Messages (11 new + 1 rename)

| Probe | Request | Facts / expected |
|---|---|---|
| `messages:probe-temperature-1-1` (renamed from `messages:probe-temperature-above`) | base body, `temperature: 1.1` | accepted (keeps the >1 observation) |
| `messages:probe-temperature-2` | base body, `temperature: 2` | accepted |
| `messages:probe-temperature-above` | base body, `temperature: 2.1` | rejected 400 |
| `messages:probe-output-config-effort-minimal` | capability body, thinking enabled, `output_config.effort: "minimal"` | `reasoning_present` (true) |
| `messages:probe-output-config-effort-medium` | ... `"medium"` | `reasoning_present` (true) |
| `messages:probe-output-config-effort-xhigh` | ... `"xhigh"` | `reasoning_present` (true) |
| `messages:probe-output-config-effort-ultra` | ... `"ultra"` | `reasoning_present` (true) |
| `messages:probe-thinking-default` | capability body without `thinking` | `reasoning_present` (true) |
| `messages:probe-tool-thinking-any` | capability body, thinking enabled, tools `[record]`, `tool_choice: {"type":"any"}` | `tool_call_present` (true) |
| `messages:probe-top_p-0.5` | base body, `top_p: 0.5` | accepted |
| `messages:probe-stop-1` | base body, `stop_sequences: ["STOP"]` | accepted |
| `messages:probe-stream-invalid` | base body, `stream: "invalid"` | rejected 422 |

### Request shaping notes

- Effort probes mirror the existing effort probe bodies: chat sets
  `reasoning_effort` on the capability body (default thinking stays on);
  responses sets `reasoning.effort`; messages sets `thinking.enabled` +
  `output_config.effort`.
- Chat history probes:
  - common messages:
    1. user: `Call the record tool with code=probe, count=1, ok=true.`
    2. assistant: `content: "Calling record."`, `reasoning_content: "The user wants the record tool called with code=probe, count=1, ok=true."` (present variant only), `tool_calls: [{"id":"call_probe_1","type":"function","function":{"name":"record","arguments":"{\"code\":\"probe\",\"count\":1,\"ok\":true}"}}]`
    3. tool: `{"role":"tool","tool_call_id":"call_probe_1","content":"{\"receipt\":\"R1\"}"}`
  - body: `thinking: {"type": "enabled"}`, `reasoning_effort: "high"`,
    `max_tokens: 256`, `tools: [chatRecordTool("record")]`; no `tool_choice`.
  - no-tools variant uses `[user "Reply with exactly: OK", assistant
    content "OK" + reasoning_content "I will reply OK.", user "Reply with
    exactly: OK"]`, `thinking.enabled`, no tools.
- Messages temperature rename keeps the old 1.1 body under the new ID; the
  old `probe-temperature-above` ID is reused for the real upper boundary 2.1
  (matches chat/responses naming).
- All new non-history probes remain single-turn raw JSON, non-streamed,
  256-token cap (base-body probes keep their existing caps).

## Implementation map

- `internal/chat/probe.go`: 13 probes; small helper for the history message
  fixtures.
- `internal/responses/probe.go`: 7 probes.
- `internal/messages/probe.go`: rename 1 probe + 11 new probes.
- Per-format `probe_test.go`: update profile fixture maps, probe counts and
  `TestFormat` lists; request-shape checks for the new parameter values
  (effort mappings, default thinking, history messages, top_p 0.5, stop,
  stream options/validity, max_tokens boundaries, temperature boundaries,
  thinking+forced tool).
- `internal/cmd/cmd_test.go`: extend the mock for the new probes — reject
  chat history tools+missing reasoning_content, chat stream_options without
  stream, invalid `stream` values, messages temperature 2.1, chat
  max_tokens 393217; return reasoning/tool-call payloads for the new fact
  probes; update counts (profile 194, compat profile 229 = 35 + 194,
  filter 194; per-format `cases_test.go` lists chat 69 / responses 75 /
  messages 50).
- `profiles/deepseek-flash.yaml`: regenerate via per-format `profile` runs,
  merge, set `reviewed: 2026-12-18` (update `review_note` to the 194-probe
  matrix: 31 sampling-boundary + 93 capability + 39 vision + 31
  model-parameter completion probes — recount actual categories at merge).
- Baseline evidence: refresh `baselines/deepseek-flash/compat-{chat,responses,messages}-profile.json`;
  update `baselines/deepseek-flash/README.md` (counts, results, findings),
  `official-contract.md` (§1–§6 “我们现状”, §9 counts, §10 findings).
- Docs: `README.md`, `docs/design.md`, `.claude/skills/llm-api-test/SKILL.md`
  counts and probe-matrix description.

## Baseline validation policy

- Documented-supported positive probes (effort mappings, default thinking,
  thinking+forced tool, top_p 0.5, stop single, chat max_tokens 393216,
  messages temperature 2, chat history with reasoning_content present and
  no-tools history) are expected accepted on the official baseline with the
  stated facts (`reasoning_present: true` / `tool_call_present: true`). A 4xx
  with an error object on one of these during baseline generation is a
  probable shape bug: inspect the error, the frozen docs and the spike
  results, fix the shape before reviewing/stamping, then rerun.
- Expected-rejected probes (history missing reasoning_content, stream_options
  without stream, invalid stream type, max_tokens 393217, messages
  temperature 2.1) should return 4xx with an error object; if official
  actually accepts, record the official outcome and note it in the baseline
  findings instead of forcing the expectation.
- Outcome-only probes are recorded as observed; 4xx without an error object
  or an unexpected 5xx aborts profile generation (`OutcomeUnexpected`).

## Risks / notes for the builder

- Renaming `messages:probe-temperature-above` changes a profile probe ID;
  old 163-probe profiles will show the new probes as `NOT_RUN` until the
  regenerated profile is used. This matches earlier renames in this repo.
- Chat history rule is shape-sensitive (spike: 400 only when the last message
  is a tool result; a trailing user turn returned 200). Probes use the
  tool-result continuation shape and record that enforcement; note the
  trailing-user observation in baseline findings as a doc-vs-baseline nuance
  if useful.
- Official accepts the effort mapping values `minimal`/`medium`/`xhigh`/`ultra`
  on all three protocols (spike); reference package treats `ultra` as a
  documented-mapping conflict (`SRC-006` maps it to max while the enum docs
  omit it) — record the observed outcome and mention the doc gap in findings.
- Adding probes makes 163-probe profiles report the new probes as `NOT_RUN`;
  regenerate the baseline profile after the slice (same as previous slices).
- Reasoning-enabled probes consume reasoning tokens under the 256 cap; keep
  the existing capability bodies and prompts (spike returned quickly).

## Out of scope / future work

- C group: model-name mapping, unsupported content blocks, responses
  item/call_id pairing, JSON/truncation semantic assertions.
- Responses reasoning-item / messages thinking-block multi-turn history
  probes (documented passback rule is chat-only in the frozen contract).
- Beta endpoints (prefix/FIM), Files API, external URL vision, image
  size/dimension limits.
- Throughput / soak baseline runs.
