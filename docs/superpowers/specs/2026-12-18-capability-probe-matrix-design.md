# Capability probe matrix design

Date: 2026-12-18
Status: draft for review

## Context and intent

`profiles/deepseek-flash.yaml` is the official baseline profile used to judge a
supplier's `deepseek-flash` (or any later model with its own baseline). Today it
contains 31 probes and all of them are common sampling boundaries (temperature,
top_p, stop, logprobs, max-token 0). Model-capability parameters (thinking /
reasoning effort, tool-call behaviour, structured output, protocol compatibility
fields) are not probed at all; only a handful of default compatibility cases
smoke-test them as single positive examples, and none of that is recorded in the
profile.

`baselines/deepseek-flash/official-contract.md` §9 lists the capability gaps
against the reference package and DeepSeek's official field contract. The
baseline flow agreed with the user:

1. Build the official baseline (`profiles/<model>.yaml` + `baselines/<model>/`).
2. Test a supplier with the same probes via
   `compatibility --profile profiles/<model>.yaml`: each probe is compared with
   the baseline snapshot (`PASS` / `FAIL` / `NOT_RUN`).
3. Supplier-provided reports (e.g. `upstream-repoorts/*.md`) are claims to
   re-measure, not the baseline itself.

This design adds capability parameters to the probe matrix. The probe set is
generic per API format, not per model: every model gets its own baseline profile
generated from its own baseline source; probes and comparison mechanics are
shared across models.

## Goals

- Add request-level capability probes to the probe matrix for all three formats
  (chat, responses, messages), covering the domains in `official-contract.md` §9
  except vision:
  - thinking / reasoning effort (levels, invalid value, on/off, budgets, summary)
  - tool calls (`tool_choice` modes, multi-tool, schema boundaries, strict,
    custom tools, built-in tools, thinking+tools)
  - structured output / decoding (`response_format` / `text.format`, verbosity,
    top_logprobs, max-token boundaries)
  - protocol compatibility fields (ignored / unsupported fields, user / user_id
    bounds, deprecated penalties)
- Record a few deterministic facts where useful (`reasoning_present`,
  `tool_call_present`) so the profile captures a minimal semantic signal in
  addition to accept/reject.
- Keep the profile schema (`version: 1`), `profile` / `compatibility` CLI and the
  supplier comparison flow unchanged.
- Surface a `--profile` model-name mismatch as a warning instead of an error:
  baseline models (`deepseek-flash`) and supplier deployment names
  (`deepseek-v4.1-flash-1214`, `deepseek-v4-flash`, `deepseek-v4-flash-0731-a`,
  Claude aliases, ...) routinely differ, so the same official profile applies to
  those deployments; the report JSON already carries both `profile.model` and
  `model`.
- Regenerate the `deepseek-flash` baseline profile and refresh the baseline docs
  and evidence.

## Non-goals

- Vision / image input probes (separate slice: needs inline image fixtures and
  per-model vision support, e.g. flash yes / v4-pro no).
- Semantic / statistical assertions: no "effort max produces more reasoning
  tokens than low", no JSON-schema conformance assertion, no tool result
  verification beyond presence. Facts are limited to deterministic presence
  markers; the probe layer stays a baseline snapshot.
- Files API, prefix completion (Beta), FIM (Beta), Beta base URL handling.
- Quality / performance materials from the reference package.
- Probe family filtering / new CLI flags (e.g. selecting probe domains).
- Changes to benchmark / cache / soak commands.
- Auto-regenerating baseline profiles during supplier tests.

## Approaches considered

- **A (chosen): extend the existing per-format probe lists.** Add capability
  probes to `probeCases` in `internal/chat`, `internal/responses`,
  `internal/messages`, reusing `probeCase` -> `profile` YAML v1. Add a `facts`
  callback to responses/messages `probeCase` (chat already has one). Supplier
  comparison works unchanged through `JudgeProbe`.
- **B (rejected): declarative probe table + generic runner.** A config DSL would
  remove some Go boilerplate but add a new engine; request shapes and fact
  extraction differ enough per format that the DSL becomes harder to read than
  Go. Violates simplicity-first.
- **C (rejected as the main route): capability checks as default PASS/FAIL
  cases.** Hardcodes model behaviour (e.g. chat `json_schema` rejection, messages
  budget ignored) and forks away from the baseline-snapshot comparison model.
  Default case count would grow; still possible later for a few fixed semantic
  checks.

## Decisions (agreed with the user)

- Probe layer = baseline snapshot + few deterministic facts, not full semantic
  assertions.
- Probe set is generic per protocol/format; model-specific behaviour is captured
  in each model's own profile. DeepSeek-specific fields (chat `user_id`, chat
  `thinking`, messages `output_config`, responses `compat_*` etc.) still live in
  the shared matrix; other models simply record their own accepted/rejected
  outcome.
- Vision is excluded from this slice.
- `--profile` model check: mismatch between `profile.model` and a configured
  model prints a warning and continues (user decision 2026-12-18); no hard
  failure because supplier deployment names differ from the official model name.

## Probe conventions

- IDs keep the existing pattern `<format>:probe-<area>-<name>`; descriptions are
  protocol-level (no model names).
- Existing 31 probes keep their request bodies and outcomes, with one rename:
  `chat:probe-max-tokens-0` (which actually sends `max_completion_tokens: 0`)
  becomes `chat:probe-max-completion-tokens-0`. The new official `max_tokens`
  probes use distinct IDs (`chat:probe-max-tokens-field-0`,
  `chat:probe-max-tokens-field-below`) so an old profile's retired
  `chat:probe-max-tokens-0` entry is ignored and new IDs report `NOT_RUN`
  rather than being judged against a different request.
- Capability probes use a minimal base body per format with a 256-token cap:
  - chat: `{model, messages:[{role:user, content: <prompt>}], max_tokens: 256}`
  - responses: `{model, input: <prompt>, max_output_tokens: 256}`
  - messages: `{model, max_tokens: 256, messages:[{role:user, content: <prompt>}]}`
- Non-thinking capability probes include the format's documented thinking-off
  control: chat `reasoning_effort: "none"`, responses
  `reasoning: {"effort": "none"}`, messages `thinking: {"type": "disabled"}`.
  Probes that test thinking themselves override / omit those fields.
- Default prompt: `Reply with exactly: OK`. Tool probes use
  `Call the record tool with code=probe, count=1, ok=true.`; JSON probes use
  `Return a JSON object: {"ok": true}`.
- Tool fixture for chat (responses uses the flat `{type:function, name,
  description, parameters}` shape; messages uses `{name, description,
  input_schema}` with the same schema):
  ```json
  {"type":"function","function":{"name":"record","description":"Record the supplied values and return a receipt.","parameters":{"type":"object","properties":{"code":{"type":"string"},"count":{"type":"integer"},"ok":{"type":"boolean"}},"required":["code","count","ok"]}}}
  ```
- Facts are computed only on 2xx responses (otherwise the facts callback returns
  nil so rejected observations carry no facts):
  - `reasoning_present`: chat `res.ReasoningContent != ""`; responses any output
    item with `type == "reasoning"`; messages any content block with
    `type == "thinking"`.
  - `tool_call_present`: `len(res.ToolCalls) > 0` in all three formats.
- Facts values are `"true"` / `"false"` strings.

## Probe inventory

### Chat (13 existing + 29 new = 42)

Existing stays unchanged except the `probe-max-completion-tokens-0` rename.

Reasoning / thinking (8):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-reasoning-effort-none` | `reasoning_effort: "none"` | reasoning_present |
| `probe-reasoning-effort-low` | `"low"` | reasoning_present |
| `probe-reasoning-effort-high` | `"high"` | reasoning_present |
| `probe-reasoning-effort-max` | `"max"` | reasoning_present |
| `probe-reasoning-effort-minimal` | `"minimal"` (compat alias) | reasoning_present |
| `probe-reasoning-effort-invalid` | `"invalid_effort"` | — |
| `probe-thinking-disabled` | `thinking: {type: "disabled"}` (no reasoning_effort field) | reasoning_present |
| `probe-thinking-enabled` | `thinking: {type: "enabled"}` (no reasoning_effort field) | reasoning_present |

Tools (11):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-tool-choice-none` | tools=[record], tool_choice "none" | tool_call_present |
| `probe-tool-choice-required` | tools=[record], tool_choice "required" | tool_call_present |
| `probe-tool-choice-named` | tools=[record], tool_choice `{type:function, function:{name:record}}` | tool_call_present |
| `probe-tool-name-128` | tool name 128 chars | — |
| `probe-tool-name-129` | tool name 129 chars | — |
| `probe-tool-name-invalid` | tool name `"bad name!"` | — |
| `probe-tool-name-duplicate` | two tools named `record` | — |
| `probe-tool-schema-empty` | parameters `{type:object, properties:{}}` | — |
| `probe-tool-strict` | function `strict: true` | — |
| `probe-multi-tool` | tools=[record, receipt], tool_choice "required" | tool_call_present |
| `probe-tool-thinking` | thinking enabled, tools=[record], tool_choice "required" | tool_call_present |

Structured output / max tokens (5):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-response-format-json-object` | response_format `{type:json_object}` + JSON prompt | — |
| `probe-response-format-json-schema` | response_format `{type:json_schema, json_schema:{name:"probe", schema:{...}}}` | — |
| `probe-response-format-invalid` | response_format `{type:invalid}` | — |
| `probe-max-tokens-field-0` | `max_tokens: 0` | — |
| `probe-max-tokens-field-below` | `max_tokens: -1` | — |

Sampling / protocol additions (4):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-user-id-512` | `user_id`: 512 `u`s | — |
| `probe-user-id-513` | `user_id`: 513 `u`s | — |
| `probe-user-id-invalid` | `user_id`: `"bad user@id"` | — |
| `probe-frequency-penalty` | `frequency_penalty: 0.5` | — |
| `probe-presence-penalty` | `presence_penalty: 0.5` | — |

### Responses (8 existing + 44 new = 52)

Reasoning (7):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-reasoning-effort-none` | `reasoning: {effort: "none"}` | reasoning_present |
| `probe-reasoning-effort-low` | `"low"` | reasoning_present |
| `probe-reasoning-effort-high` | `"high"` | reasoning_present |
| `probe-reasoning-effort-max` | `"max"` | reasoning_present |
| `probe-reasoning-effort-invalid` | `"invalid_effort"` | — |
| `probe-reasoning-summary-auto` | `reasoning: {effort:"none", summary:"auto"}` | — |
| `probe-reasoning-default` | omit `reasoning` | reasoning_present |

Structured output / decoding (8):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-text-format-text` | text `{format:{type:"text"}}` | — |
| `probe-text-format-json-object` | text format json_object + JSON prompt | — |
| `probe-text-format-json-schema` | text format `{type:"json_schema", name:"probe", schema:{...}}` + JSON prompt | — |
| `probe-text-format-invalid` | text format `{type:"invalid"}` | — |
| `probe-text-verbosity-low` | text `{verbosity:"low"}` | — |
| `probe-top-logprobs-0` | `top_logprobs: 0` | — |
| `probe-top-logprobs-20` | `top_logprobs: 20` | — |
| `probe-top-logprobs-21` | `top_logprobs: 21` | — |
| `probe-max-tokens-below` | `max_output_tokens: -1` | — |

Tools (11):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-tool-choice-none` | tools=[record], tool_choice "none" | tool_call_present |
| `probe-tool-choice-required` | tools=[record], tool_choice "required" | tool_call_present |
| `probe-tool-choice-named` | tools=[record], tool_choice `{type:"function", name:"record"}` | tool_call_present |
| `probe-tool-name-128` | tool name 128 chars | — |
| `probe-tool-name-129` | tool name 129 chars | — |
| `probe-tool-name-invalid` | tool name `"bad name!"` | — |
| `probe-tool-name-duplicate` | two tools named `record` | — |
| `probe-multi-tool` | tools=[record, receipt], tool_choice "required" | tool_call_present |
| `probe-custom-apply-patch` | tools `[{type:"custom", name:"apply_patch"}]` | — |
| `probe-custom-unknown` | tools `[{type:"custom", name:"unsupported_custom"}]` | — |
| `probe-builtin-web-search` | tools `[{type:"web_search"}]` | — |

Compatibility fields (14, body delta is one field on the capability base):
| Probe | Field |
|---|---|
| `probe-compat-previous-response-id` | `previous_response_id: "resp_nonexistent_probe"` |
| `probe-compat-conversation` | `conversation: "conv_probe"` |
| `probe-compat-metadata` | `metadata: {probe: "synthetic"}` |
| `probe-compat-include` | `include: ["reasoning.encrypted_content"]` |
| `probe-compat-prompt` | `prompt: {id: "pmpt_probe"}` |
| `probe-compat-truncation` | `truncation: "auto"` |
| `probe-compat-service-tier` | `service_tier: "auto"` |
| `probe-compat-safety-identifier` | `safety_identifier: "synthetic"` |
| `probe-compat-prompt-cache-key` | `prompt_cache_key: "probe_cache_key"` |
| `probe-compat-prompt-cache-retention` | `prompt_cache_retention: "24h"` |
| `probe-compat-context-management` | `context_management: []` |
| `probe-compat-stream-options` | `stream_options: {include_usage: true}` |
| `probe-compat-parallel-tool-calls` | `parallel_tool_calls: false` |
| `probe-compat-max-tool-calls` | `max_tool_calls: 1` |

User field (3):
| Probe | Field |
|---|---|
| `probe-user-512` | `user`: 512 `u`s |
| `probe-user-513` | `user`: 513 `u`s |
| `probe-user-invalid` | `user`: `"bad user@id"` |

### Messages (10 existing + 20 new = 30)

Thinking / effort (7):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-thinking-disabled` | base has `thinking: {type:"disabled"}` | reasoning_present |
| `probe-thinking-enabled` | `thinking: {type:"enabled"}` | reasoning_present |
| `probe-thinking-budget-ignored` | `thinking: {type:"enabled", budget_tokens: 1}` | reasoning_present |
| `probe-output-config-effort-low` | thinking enabled + `output_config: {effort:"low"}` | reasoning_present |
| `probe-output-config-effort-high` | thinking enabled + `"high"` | reasoning_present |
| `probe-output-config-effort-max` | thinking enabled + `"max"` | reasoning_present |
| `probe-output-config-effort-invalid` | thinking enabled + `{effort:"invalid_effort"}` | — |

Tools (5):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-tool-choice-none` | tools=[record], tool_choice `{type:"none"}` | tool_call_present |
| `probe-tool-choice-any` | tools=[record], tool_choice `{type:"any"}` | tool_call_present |
| `probe-tool-choice-named` | tools=[record], tool_choice `{type:"tool", name:"record"}` | tool_call_present |
| `probe-tool-disable-parallel` | tool_choice `{type:"auto", disable_parallel_tool_use:true}` | — |
| `probe-tool-cache-control` | record tool with `cache_control: {type:"ephemeral"}` | — |

Protocol compatibility fields (6):
| Probe | Field |
|---|---|
| `probe-compat-container` | `container: "probe"` |
| `probe-compat-mcp-servers` | `mcp_servers: []` |
| `probe-compat-service-tier` | `service_tier: "auto"` |
| `probe-compat-top-k` | `top_k: 3` |
| `probe-compat-metadata-user-id` | `metadata: {user_id: "probe"}` |
| `probe-compat-metadata-user-id-invalid` | `metadata: {user_id: "bad user@id"}` |
| `probe-compat-metadata-other` | `metadata: {other: "probe"}` |

Max tokens (1):
| Probe | Request delta | Facts |
|---|---|---|
| `probe-max-tokens-below` | `max_tokens: -1` | — |

Totals: 42 chat + 52 responses + 30 messages = 124 probes (31 existing + 93 new).

## Implementation map

- `internal/chat/probe.go`: capability base helper, new probe cases, facts
  helpers (`chatReasoningPresent`, `chatToolCallPresent`); rename
  `probe-max-tokens-0` -> `probe-max-completion-tokens-0`.
- `internal/responses/probe.go`: add `facts func(*Result) map[string]string` to
  `probeCase` (same pattern as chat), new probe cases, facts helpers.
- `internal/messages/probe.go`: same facts callback addition as responses, new
  probe cases, facts helpers.
- `internal/cmd/compatibility.go`: when `--profile` is loaded and
  `prof.Model != model` for a configured model, print a warning line in the text
  output naming both models and continue (no exit-code change); the matching
  case prints nothing. The JSON report already carries both `profile.model` and
  `model`.
- `internal/profile`: no schema change (v1). Profile command unchanged.
- Docs: README probe matrix section (counts/lists), `docs/design.md` probe matrix
  section, `.claude/skills/llm-api-test/SKILL.md` probe counts/list,
  `baselines/deepseek-flash/official-contract.md` §9 coverage table,
  `baselines/deepseek-flash/README.md`.
- Baseline regeneration (after code lands): run `profile` per format against
  DeepSeek official (OpenAI-style config for chat/responses, Anthropic-style for
  messages), merge `probes` maps into `profiles/deepseek-flash.yaml`, review and
  stamp `reviewed`; rerun `compatibility --profile` self-check JSONs in
  `baselines/deepseek-flash/`; update baseline docs with new counts and observed
  facts/outcomes.

## Tests

- Format probe unit tests (`internal/chat/probe_test.go`,
  `internal/responses/probe_test.go`, `internal/messages/probe_test.go`):
  - update probe count assertions and profile fixture builders (new probes,
    renamed max-token probe);
  - test request shapes for representative new probes (reasoning_effort,
    thinking, tool_choice, response_format/text.format, compat fields, user
    bounds);
  - test facts extraction (`reasoning_present`, `tool_call_present`) from
    synthetic success responses and that rejected responses carry no facts;
  - probe match runs with matching profile model (no warning).
- `internal/cmd/cmd_test.go` mock server: extend chat/responses/messages payload
  handling to return capability responses (reasoning content / reasoning items /
  thinking blocks, tool calls when tools/tool_choice require them) and to reject
  a few boundary cases (invalid effort, overlong tool name, invalid tool name,
  duplicate tool name, max_tokens <= 0, user_id > 512, top_logprobs > 20,
  unknown custom tool, etc.) so `TestProfileGenerate` and other mock tests get
  deterministic mixed outcomes.
- `internal/cmd/profile_test.go`: update expected probe count 31 -> 124; assert
  representative new outcomes/facts in the generated profile.
- `internal/cmd/compatibility_profile_test.go`: add model-mismatch test (same
  exit code as matching run, warning text names both models, probes still
  judged) and keep the matching test green (no warning).
- Run `make verify` and `go test -count=1 ./...`.

## Risks / notes for the builder

- Real baseline outcomes for new probes are unknown until run against DeepSeek
  official; some shapes may need adjustment if the API returns 4xx without an
  error object (which would be `OutcomeUnexpected` and abort profile generation).
  Run the real baseline after unit tests pass and adjust only request shapes /
  facts, not the probe framework.
- Fact flakiness: `reasoning_present` for effort high/max and `tool_call_present`
  for required/named tool_choice should be deterministic with the fixed prompts
  and caps; if the real baseline shows an exception, drop the fact for that probe
  rather than loosening the matcher.
- Existing 31-probe profiles lack new probes: `compatibility --profile` on an old
  profile will report the new probes as `NOT_RUN` (`probe not in profile`). The
  retired ID `chat:probe-max-tokens-0` is absent from the new code and the new
  `max_tokens` probes use distinct IDs, so old profile entries are ignored
  rather than judged against a different request. This is expected; regenerate
  and review baseline profiles when upgrading.
- Supplier deployment model names differ from the official model name; the
  model-mismatch warning is expected there and does not block comparison.
- PR #29 (baseline docs) is open; this branch starts from its commit. Rebase onto
  `upstream/main` once #29 merges before opening the feature PR.

## Out of scope / future work

- Vision probes (inline images: PNG/JPEG/GIF/WebP, detail, MIME mismatch,
  corrupt, role rules).
- Semantic checks (effort effect on reasoning tokens, tool result correctness,
  JSON-schema output conformance) as assertions.
- Probe domain selection flags / per-model probe subsets.
- Files API / prefix / FIM endpoints.
