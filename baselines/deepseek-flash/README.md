# deepseek-flash official baseline (2026-12-18)

Baseline standard reference for supplier admission (cuberouter): a supplier of
`deepseek-flash` is compared against these results.

- Provider: DeepSeek official
  - OpenAI-style: `https://api.deepseek.com` (chat + responses)
  - Anthropic-style: `https://api.deepseek.com/anthropic` (messages)
- Model: `deepseek-flash` (DeepSeek-V4.1-Flash)
- Baseline date: 2026-12-18
- Tool: `llm-api-test` at `59d529c` (model-parameter probes branch; profile and self-check evidence
  regenerated with this build; default compat and latency/cache evidence were produced earlier
  at `01fe705`)
- Profile: `profiles/deepseek-flash.yaml` (194 probes: chat 69 + responses 75 + messages 50 — 44 sampling-boundary + 111 capability + 39 vision probes; 142 accepted / 52 rejected; `reviewed: 2026-12-18`)
- Official contract: `official-contract.md` (DeepSeek docs frozen snapshot 2026-09-24 + coverage/gap analysis)
- Local configs (gitignored, hold the API key): `upstream.config/config.deepseek.yaml`,
  `upstream.config/config.deepseek.anthropic.yaml` (same key, base_url `.../anthropic`)

## Artifacts

| File | What |
|---|---|
| `compat-{chat,responses,messages}.json` | default compatibility runs (35 cases across 3 formats; full evidence) |
| `compat-{chat,responses,messages}-profile.json` | self-check with `--profile` (default cases + 194 probes; all probes matched) |
| `latency-{chat,responses,messages}.json` | `--scenario all`: short / long-input / long-output, 20×1 serial, fresh connection, reasoning-effort none |
| `cache-groups-{chat,responses,messages}.json` | `--design groups`: 8 groups × 4 phases, cache-wait 3s, reasoning-effort none; messages ran with `--messages-total-input exclusive` |
| `../../profiles/deepseek-flash.yaml` | reviewed compatibility probe baseline (194 probes) |
| `official-contract.md` | official parameter contract, reference-package coverage, gaps, doc-vs-baseline differences |

Text reports and progress logs are not stored; JSON artifacts carry the same
data (`-o` output) and the tables below summarize them.

## Using this baseline for a supplier

- **Compatibility** — run per format with the reviewed profile:
  `./llm-api-test compatibility -c <supplier-config> --api-format <chat|responses|messages> --profile profiles/deepseek-flash.yaml -o <out>.json`
  - Probes: PASS = outcome/facts match the official baseline, FAIL = mismatch, NOT_RUN = no profile entry.
  - Default cases: compare against the baseline's own outcome, not against "all PASS". The official
    baseline itself has one expected FAIL: `chat:invalid-param` (see Findings 1).
  - messages needs the supplier's Anthropic-style config; chat/responses use the OpenAI-style one.
- **Latency** — run `--scenario all --reasoning-effort none --fresh-connection` per format and compare
  p50/p90 per scenario with the table below.
- **Cache** — run `--design groups --groups 8 --cache-wait 3s --reasoning-effort none` per format
  (messages adds `--messages-total-input exclusive`); compare warm hit rate, token coverage,
  cold pollution, and the signed paired warm−cold TTFT median.
- **Not in this baseline yet**: throughput, soak, and the remaining gaps listed in
  `official-contract.md` §9 (external image URLs, Files API `file_id`, image size/dimension
  limits, semantic assertions, multi-turn/context contract probes, Files/prefix/FIM).

## Results

### Compatibility

Default cases (35): chat 10/11 PASS, responses 13/13 PASS, messages 11/11 PASS.

- `chat:invalid-param` **FAIL: expected rejection, got HTTP 200** — official DeepSeek ignores
  `max_completion_tokens: -1`. Verified: `max_completion_tokens: -1` → 200,
  `max_tokens: -1` → 422, `max_tokens: 0` → 400 (`valid range of max_tokens is [1, 393216]`);
  non-streamed re-check also 200.

Profile probes (194; self-check 194/194 PASS on all 3 formats): 142 accepted / 52 rejected.

Sampling boundaries:

- `top_p: 0` rejected (400) on all formats; `top_p: 1` and `top_p: 0.5`
  accepted; `top_p: 1.1` rejected.
- max tokens 0: chat `max_completion_tokens: 0` accepted (200; field ignored),
  chat `max_tokens: 0` rejected 400 / `-1` rejected 422; responses
  `max_output_tokens: 0` rejected 400 / `-1` rejected 422; messages
  `max_tokens: 0` rejected 400 / `-1` rejected 422. Chat upper bound:
  `max_tokens: 393216` accepted, `393217` rejected 400 (`valid range
  [1, 393216]`).
- `stop` / `stop_sequences` 16 accepted / 17 rejected (chat, messages);
  chat `stop` single string accepted; messages `stop_sequences` one item
  accepted; `logprobs` 0 and 20 accepted (`logprobs_present: true`), 21
  rejected (chat); responses `top_logprobs` 0/20 accepted, 21 rejected.
- chat / responses temperature: 0 and 2 accepted, -0.1 and 2.1 rejected.
- messages temperature: 0, 1, 1.1, **2 accepted** (official Anthropic-compat
  range [0,2]); -0.1 and **2.1 rejected 400**.
- `stream` validation: `stream: "invalid"` rejected 422 on all three formats;
  chat `stream_options: {"include_usage": true}` without `stream: true`
  rejected 400.
- `user_id` / `user`: length 512 accepted, 513 rejected (400); invalid characters
  (`"bad user@id"`) **accepted** on chat, responses and messages metadata (see Findings).

Capability probes:

- chat (36): `reasoning_effort` none/low/high/max/minimal/medium/xhigh/ultra
  accepted with `reasoning_present` false only for `none`; `invalid_effort`
  rejected 422; default thinking (no fields) accepted with `reasoning_present:
  true`; `thinking` disabled/enabled toggles `reasoning_present`; reasoning
  history with tools: assistant `reasoning_content` present accepted, missing
  `reasoning_content` with tool-result continuation rejected 400; no tools
  history with `reasoning_content` accepted; `tool_choice` none/required/named
  and multi-tool/thinking+tools accepted with `tool_call_present` false only
  for `none`; tool name 128 accepted, 129/invalid/duplicate rejected 400;
  empty schema and `strict` accepted; `response_format` json_object and
  **json_schema accepted**, invalid rejected 422; `frequency_penalty` /
  `presence_penalty` accepted (ignored).
- responses (49): `reasoning.effort` none/low/high/max/minimal/medium/xhigh/ultra
  and default accepted with `reasoning_present` (false only for `none`),
  invalid rejected 422; `reasoning.summary` accepted; thinking+required tool
  accepted with `tool_call_present: true`; `text.format`
  text/json_object/json_schema accepted, invalid rejected 422;
  `text.verbosity` accepted; `tool_choice` none/required/named and multi-tool
  accepted with `tool_call_present`; tool name 128 accepted,
  129/invalid/duplicate rejected; custom `apply_patch` and builtin
  `web_search` accepted, unknown custom rejected 400; all 14 protocol-compat
  fields **accepted** (200); `user` 512 accepted / 513 rejected.
- messages (26): `thinking` disabled/enabled and `budget_tokens: 1` accepted
  with `reasoning_present` (false only when disabled); default thinking (no
  `thinking` field) accepted with `reasoning_present: true`;
  `output_config.effort` low/high/max/minimal/medium/xhigh/ultra accepted
  (reasoning present), invalid rejected 422; `tool_choice` none/any/named
  accepted with `tool_call_present` false only for none; thinking+any tool
  accepted with `tool_call_present: true`; `disable_parallel_tool_use` and
  tool `cache_control` accepted; compat fields (`container`, `mcp_servers`,
  `service_tier`, `top_k`, `metadata.user_id` valid/invalid/other) accepted;
  `max_tokens: -1` rejected 422.

Vision probes (39; inline 240×120 3-red-square fixtures, thinking disabled):

- All positive probes accepted with `image_answer_ok: "true"` on all formats:
  PNG/JPEG/GIF/WebP, `detail` low/high/auto (chat/responses), MIME mismatch
  (PNG bytes declared image/jpeg — content-based detection works),
  chat `file_data`, responses `developer` role, and two images (answer 6).
- Outcomes: `detail: invalid_detail` rejected 422 (chat/responses); corrupt
  image data rejected 400 (all formats); responses `input_image` missing
  source rejected 400 and with both `image_url` + `file_id` rejected 422;
  `assistant` role image rejected 400 (all formats); **`system` role image
  accepted 200** on all formats (see Findings; recorded as accepted, no fact).
- messages: no `detail` field; PNG/JPEG/GIF/WebP, MIME mismatch and two images
  accepted with `image_answer_ok: "true"`; corrupt/assistant-role rejected. 

### Latency (20×1 serial, fresh connection, reasoning-effort none; p50/p90 in ms)

| Format | Scenario | TTFB | TTFT | Total | Assertion | Failed |
|---|---|---|---|---|---|---|
| chat | short | 177 / 221 | 248 / 439 | 327 / 485 | 20/20 | 0 |
| chat | long-input | 174 / 261 | 284 / 575 | 375 / 649 | 20/20 | 0 |
| chat | long-output | 181 / 587 | 288 / 897 | 733 / 1509 | 20/20 | 0 |
| responses | short | 177 / 624 | 259 / 647 | 318 / 755 | 20/20 | 0 |
| responses | long-input | 230 / 484 | 362 / 581 | 450 / 670 | 20/20 | 0 |
| responses | long-output | 262 / 568 | 385 / 605 | 963 / 1460 | 20/20 | 0 |
| messages | short | 184 / 264 | 274 / 412 | 328 / 533 | 20/20 | 0 |
| messages | long-input | 137 / 303 | 244 / 452 | 319 / 517 | 20/20 | 0 |
| messages | long-output | 193 / 414 | 278 / 451 | 759 / 1073 | 20/20 | 0 |

All formats: Valid 20/20 TTFB/TTFT/Total, Slow 0/20 (>5s/>10s/>20s), assertion 20/20, failed 0.

### Cache (groups: 8 groups × 4 phases, serial streamed, cache-wait 3s, reasoning-effort none)

| Format | Contract | hits (prewarm / warm1 / cold / warm2) | Token coverage | Warm−cold TTFT median | Cold pollution | Assertion | Verdict |
|---|---|---|---|---|---|---|---|
| chat | inclusive | 0, 8/8, 0, 8/8 | 94.7% | +99 ms | 0 | 32/32 | cache observed |
| responses | inclusive | 0, 8/8, 0, 8/8 | 94.7% | +12 ms | 0 | 32/32 | cache observed |
| messages | exclusive | 0, 8/8, 0, 8/8 | 94.7% | +35 ms | 0 | 32/32 | cache observed |

Raw tokens per group: chat/responses warm `input_tokens≈2568`, `cached≈2432` (inclusive);
messages warm `input_tokens≈138`, `cached≈2432`, total ≈ 2570 (exclusive).
`cache_write` is 0 on all probes (DeepSeek automatic prefix cache; no cache-creation accounting).

## Findings / known baseline deviations

1. **`chat:invalid-param` FAIL is expected on official DeepSeek**: it ignores `max_completion_tokens`
   (the documented chat field is `max_tokens`); probes record `chat:probe-max-completion-tokens-0: accepted`.
   A DeepSeek-compatible supplier likely shows the same. Do not "fix" the baseline by hiding it.
2. **messages is served by the same key at `https://api.deepseek.com/anthropic`** (x-api-key,
   anthropic-version ignored); `config.deepseek.yaml` alone covers chat + responses only.
3. **messages total-input contract is exclusive**: repeated cacheable prompt showed cold
   `input_tokens=2539, cache_read=0`; warm `input_tokens=235, cache_read=2304` (total 2539);
   `cache_creation_input_tokens` stays 0. Use `--messages-total-input exclusive`.
4. **Warm−cold TTFT median is positive on all three formats** (+99 / +12 / +35 ms): 100% cache hits
   did not lower TTFT vs cold. The signed value is the measurement, not a pass/fail gate.
5. **Token coverage 94.7%, not 100%**: cached prefix covers ~2432 of ~2569 tokens; the trailing
   `Return exactly CACHE_OK.` region is uncached. Expected for the 140-line group prompt.
6. **Profiles spanning two configs were merged manually**: `profile` runs per `--api-format` (no
   comma list; `--api-format all` fails the messages preflight on an OpenAI-style config).
   Three `profile` runs → merge `probes` maps into `profiles/deepseek-flash.yaml` → stamp `reviewed`.
7. **Doc vs baseline** (2026-12-18 capability + vision runs): `seed`, `prompt_cache_key`,
   `cache_control`, `text.verbosity`, `reasoning.summary` are accepted although the official
   field docs do not list them or mark them ignored/no-op; chat `response_format: json_schema`
   and `user_id`/`user` invalid characters are accepted despite documented constraints; all 14
   responses compat fields and messages compat fields are accepted (200) although docs mark them
   unsupported/ignored; messages `metadata.user_id` invalid characters are accepted; vision
   image in `system` role is accepted 200 on all formats (responses docs say system images
   return 400; `assistant` role images are rejected 400 as documented). See
   `official-contract.md` §10 for the full list.
8. **Model-parameter observations** (2026-12-18): effort mapping values
   `minimal`/`medium`/`xhigh`/`ultra` are accepted with reasoning present on all three
   protocols (SRC-006 maps minimal→low, medium/xhigh→high, ultra→max; the enum docs omit
   `ultra`); default thinking is on (chat/messages no-field probes return reasoning).
   Chat reasoning history with tools requires `reasoning_content` on a tool-result
   continuation (missing → 400); a trailing user turn in the same history returns 200 with no
   reasoning in the spike (probes use the tool-result shape); no-tools history accepts and
   ignores it. Messages temperature range is [0,2] (2 accepted, 2.1 rejected 400); chat
   `max_tokens` range is [1,393216] (393216 accepted, 393217 rejected 400); `stream: "invalid"`
   is rejected 422 on all formats and chat `stream_options` without `stream: true` is rejected
   400; `top_p: 0.5` is accepted on all formats (clamping to 0.95 is not distribution-tested).

## Reproduce

```bash
make build

# compatibility (per format; messages uses the anthropic-style config)
./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format chat -o baselines/deepseek-flash/compat-chat.json
./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format responses -o baselines/deepseek-flash/compat-responses.json
./llm-api-test compatibility -c upstream.config/config.deepseek.anthropic.yaml --api-format messages -o baselines/deepseek-flash/compat-messages.json

# profile: generate per format, merge probes maps into profiles/deepseek-flash.yaml, review + set reviewed
./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format chat -o /tmp/p.chat.yaml
./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format responses -o /tmp/p.responses.yaml
./llm-api-test profile -c upstream.config/config.deepseek.anthropic.yaml --api-format messages -o /tmp/p.messages.yaml

# profile self-check (all probes must match)
./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format chat --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-chat-profile.json
./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format responses --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-responses-profile.json
./llm-api-test compatibility -c upstream.config/config.deepseek.anthropic.yaml --api-format messages --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-messages-profile.json

# latency scenario suite (per format)
./llm-api-test latency -c upstream.config/config.deepseek.yaml --api-format chat --scenario all --reasoning-effort none --fresh-connection -o baselines/deepseek-flash/latency-chat.json
./llm-api-test latency -c upstream.config/config.deepseek.yaml --api-format responses --scenario all --reasoning-effort none --fresh-connection -o baselines/deepseek-flash/latency-responses.json
./llm-api-test latency -c upstream.config/config.deepseek.anthropic.yaml --api-format messages --scenario all --reasoning-effort none --fresh-connection -o baselines/deepseek-flash/latency-messages.json

# cache groups (per format; messages needs --messages-total-input exclusive)
./llm-api-test cache -c upstream.config/config.deepseek.yaml --design groups --api-format chat --groups 8 --cache-wait 3s --reasoning-effort none -o baselines/deepseek-flash/cache-groups-chat.json
./llm-api-test cache -c upstream.config/config.deepseek.yaml --design groups --api-format responses --groups 8 --cache-wait 3s --reasoning-effort none -o baselines/deepseek-flash/cache-groups-responses.json
./llm-api-test cache -c upstream.config/config.deepseek.anthropic.yaml --design groups --api-format messages --groups 8 --cache-wait 3s --reasoning-effort none --messages-total-input exclusive -o baselines/deepseek-flash/cache-groups-messages.json
```

## Baseline standard notes

- A baseline is dated and tool-versioned; artifacts come from the official source only (no supplier
  data mixed in), and API keys stay in local gitignored configs.
- Re-baseline when the tool's case/probe matrix changes, the official model version changes, or the
  official docs change; keep `generated` and `reviewed` in the profile and update this README.
- A baseline may contain expected FAILs and doc-vs-behavior differences; record them explicitly
  (Findings) instead of editing results to look clean.
