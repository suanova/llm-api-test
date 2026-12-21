# llm-api-test

A small Go CLI that tests LLM API compatibility and benchmarks against OpenAI-compatible and Anthropic-compatible endpoints. It speaks the raw HTTP wire format — no SDK — so it exercises what a compatible server actually accepts and returns.

## What each test measures & costs

Estimated token spend per default run. Rough figures: English ≈ 4 chars per
token, prompts differ slightly per model/tokenizer, and `usage` reporting
varies by provider — the authoritative numbers are the provider's own usage
fields, echoed in the `-o report.json` output.

| Test | Default load | Prompt | Gen cap | Est. tokens per run |
|---|---|---|---|---|
| `compatibility` | 53 cases per model by default (17 chat / 19 responses / 17 messages; the 3 tool cases, 3 multi-tool cases, 3 thinking-tool cases and 3 multi-turn cases send a second request, so 65 requests per model); plus 208 opt-in probe cases (chat 72 / responses 81 / messages 55: 44 sampling-boundary + 125 capability + 39 vision probes) when `--profile` is set or a probe is selected by name; a format's remaining cases are skipped (`NOT_RUN`) once its first selected case is a non-`PASS` `basic` | tiny prompts (`"Reply with exactly the word: pong"`, `"Say: hello"`, multi-turn recall, tool-closure and multi-tool prompts, truncation prompt, JSON-escape prompt, parameter probes, inline 240×120 image prompts) | none for chat/responses (the provider's default); 32 for truncation, 1024 for messages and multi-turn messages, 4096 for `messages:thinking` (1024 of it a thinking budget) and `messages:thinking-tool-use`; 256 for probe bodies (32 for the thinking-budget probe) | ~1-2k total: most cases are a few dozen tokens, `responses:reasoning` (effort `high`, uncapped) and `messages:thinking` dominate. Seconds to ~a minute; the whole run is capped at 10 minutes; profile generation runs 208 probes (~3-4 minutes, incl. 39 inline-image requests) |
| `sanity` | 18 questions × 3 formats (54 requests) by default; `--api-format` selects formats | 18 deterministic quality-sanity prompts across six domains (arithmetic, logic, code, SQL, extraction, instruction following) | 2048 (non-streamed, thinking disabled) | ~1-2k tokens per format; seconds |
| `semantics` | 13 requests × 3 formats (39) by default; `--api-format` selects formats | reasoning effort low/high on a pinned arithmetic prompt (2) + random-word sampling prompt (3 temp-0, 4 temp-1, 4 top_p-low; observation-only) | 4096 for reasoning, 32 for sampling | ~1-2k tokens per format (reasoning calls dominate); seconds |
| `latency` | 10 iters × 5 concurrency = 50 requests; `--scenario all` runs 3 scenarios × 20 serial per format (180 requests across 3 formats); `--scenario reasoning` is an opt-in reasoning-heavy preset (20×1 latency, 3×1 throughput) | `"Reply with exactly the word: pong"`, or the three scenario prompts (short arithmetic, 180-line prefix + arithmetic, JSON array 1..100) | 4096 (unused for pong; scenario answers are short except long-output) | ~1k default; scenario suite ≈ ~30k input + ~7k output per format, still cheap; seconds to a couple of minutes |
| `throughput` | 3 iters × 3 concurrency = 9 requests; `--scenario reasoning` is the opt-in reasoning-load preset | ~3000-word article task (short instruction, long generation) | 4096 \* | ~40-60k output; ~3-5 min |
| `cache` | session: 1 session, 8 turns (default); groups: 8 groups × 4 phases per format = 32 streamed requests (96 across 3 formats); ttl: 3 streamed probes per format plus `--cache-wait` and `--ttl-wait` | session: ~2k-token system prompt + 170-line knowledge base + 6 tool schemas, then one question per turn; groups: 140-line inventory prefix per group branch + `Return exactly CACHE_OK.` | 300 per turn / probe | session ~50k input per session (~90% served from cache on warm turns), ~2.4k output max; groups ~48k input + ~5k output per format |
| `soak` | 1 hour: ~120 short turns + 12 long turns (`--long-every 10`) | short: `"Reply with exactly the word: ok"`; long: ~400-500-word writing task | 64 / 512 | ~10-15k total; the cost is an hour of run time, not tokens |

The rows are per default run: `chat` only, except for `compatibility` and
`sanity`, which default to all three formats. `--api-format all` widens a
benchmark or `cache` run to 3 formats and a `soak` run to 3 (each format is
its own request set or session, run in sequence), so multiply accordingly —
and every model in the config multiplies again.

\* Generation caps are best-effort: some providers (e.g. DeepSeek v4) ignore
them, so a thorough prompt can run longer and output more than the cap — the
per-request timeout is the real bound. The same caveat applies to the soak
long-turn budget.

What each test is for:

- **`compatibility`** — whether the endpoint implements each format's feature
  surface (params accepted, response shape as specified), as pass/fail rather
  than numbers. One short request per case (tool, multi-tool, thinking-tool and
  multi-turn cases use two),
  so it is the cheap test; run it first to find out which formats are worth
  benchmarking at all.
- **`sanity`** — deterministic quality sanity (sanity-v1): 18 simple
  questions across arithmetic, logic, code, SQL, extraction and instruction
  following, graded by exact answer or JSON equality. Confirms basic output
  quality on the endpoint; it is not a benchmark or leaderboard.
- **`semantics`** — opt-in parameter-semantics observation (semantics-v1):
  whether reasoning effort changes reasoning/output tokens, temperature 0
  repeatability, high-temperature diversity, and low-`top_p` consistency.
  Records facts only (no pass/fail gate); not part of the admission profile.
- **`latency`** — per-request round-trip and time-to-first-token under light
  load. Cheap enough to run repeatedly; use it to compare endpoints
  (TTFB/TTFT/Total percentiles).
- **`throughput`** — steady-state generation speed (TPOT/TPS) on a long
  output. The expensive one: one 3×3 run ≈ 50k+ output tokens, about the
  same as an hour of `soak`. Run it when you need generation-speed numbers,
  not as a default check.
- **`cache`** — whether the endpoint's prompt caching actually hits on a
  session-shaped workload (system + tools + growing history), a controlled
  cold/warm groups design, or an optional TTL-expiry probe. Input tokens
  dominate, but warm turns should be mostly cache reads; a run is cheap on
  providers with low cache-read pricing.
- **`soak`** — long-window gateway/proxy stability (drops, stalls, 5xx/429
  bursts, latency drift). Token cost is trivial; what it costs you is the
  run time (an hour by default).

## Install / build

```bash
curl -fsSL https://raw.githubusercontent.com/suanova/llm-api-test/main/install.sh | bash
```

Installs the latest release into `~/.local/bin` (no sudo). Pin a version with
`... | bash -s -- v1.2.3`, or set `INSTALL_DIR=/usr/local/bin` to install
system-wide. The script covers linux and macOS; on Windows, download the `.zip`
from the release page instead. If GitHub is slow from where you are, curl's proxy
variables apply to the whole pipeline:
`HTTPS_PROXY=socks5h://127.0.0.1:1080 curl -fsSL ... | bash`.

Or build from source:

```bash
go build -o llm-api-test ./cmd/llm-api-test # or: make build
./llm-api-test version                     # print the build version and commit
```

Prebuilt binaries for linux, macOS, and Windows (amd64/arm64) are attached to
each release.

## Configure

Copy the sample config and edit it:

```bash
cp config.example.yaml config.yaml
```

```yaml
base_url: https://api.openai.com/v1    # /v1 is added automatically if missing
models:
  - gpt-4o-mini
api_key: sk-REPLACE_ME

# Live-call gate: set true only after reviewing the provider's current API
# contract; record sources, date and key changes in contract_review_note.
contract_reviewed: true
contract_review_note: "checked provider docs 2026-12-21; model/endpoint/fields unchanged"

# Optional per-run budget/safety guardrails (0 or omitted disables each).
limits:
  max_requests: 950
  timeout_seconds: 90
  max_output_tokens: 4096
  max_input_bytes: 100000
  max_estimated_cost: 60        # in the provider's billing currency
  input_cost_per_million: 8
  output_cost_per_million: 28
```

### Contract review gate and guardrails

- **`contract_reviewed`** is mandatory for every command that sends requests
  (`compatibility`, `profile`, `sanity`, `latency`, `throughput`, `cache`,
  `soak`). With `false` or missing, the command exits `2` before any network
  call. Review the provider's current contract first (model IDs, endpoints,
  fields, defaults, limits) and record sources/date/key changes in
  `contract_review_note`. `report`, `list` and `version` do not send requests
  and do not need it.
- **`limits`** is an optional per-command guard checked at the HTTP client
  layer for every request:
  - `max_requests` — hard cap on live HTTP requests in the run (including
    negative probes and retries; once reached, further requests are refused
    locally and recorded as failures with `guard: request limit reached`);
  - `timeout_seconds` — per-request timeout (0–600; 0 disables). It bounds the
    whole request including streamed reads;
  - `max_output_tokens` — refuse requests whose explicit `max_tokens` /
    `max_completion_tokens` / `max_output_tokens` exceeds the cap. Requests
    that omit a generation cap are allowed (needed for protocol-default
    probes); reserves `max_output_tokens` for them in the cost estimate;
  - `max_input_bytes` — refuse request bodies larger than the cap;
  - `max_estimated_cost` — cumulative upper-bound estimate; requires
    `max_output_tokens` plus both per-million prices. Each request reserves
    `body_bytes * input_price + output_cap * output_price` per million before
    it is sent; once the next request would exceed the budget, it is refused
    locally. The estimate is conservative (bytes are an input-token upper
    bound) and is also charged for failed requests.
- Guard refusals happen before any HTTP call; evidence already collected is
  retained. A refusal in a compatibility/sanity case shows up as a failing
  case with the `guard:` message.

To test several models against the same endpoint, list them; each model runs
the full case set in turn.

Any field can also be set via environment variables, which override the file:

- `OPENAI_BASE_URL`
- `OPENAI_MODEL` — comma-separated for multiple models, e.g. `gpt-4o-mini,gpt-4.1-mini`
- `OPENAI_API_KEY`

So you can keep the key out of the file entirely:

```bash
export OPENAI_API_KEY=sk-...
```

CLI flags override config: `--base-url`, `--api-key`, `-m/--models`.

## Run

Common flags (all subcommands):

```
      --base-url string      base URL, overrides config `base_url`
      --api-key string       API key, overrides config `api_key`
  -m, --models stringArray   models to test, overrides config `models`
  -c, --config string        path to config file (default "config.yaml")
      --no-stream            disable streaming (default: requests are streamed)
      --http-debug           dump HTTP request/response to stderr (sensitive headers redacted)
  -o, --out string           write the JSON report to this file; text report still goes to stdout (refuses an existing file unless --force)
      --force                overwrite an existing -o output file
  -v, --verbose              print raw response body on each case
```

### Compatibility

Each API format has a set of compatibility cases with stable IDs (`<format>:<name>`). All requests are streamed by default (`--no-stream` disables streaming); "accepted" means the endpoint returns 2xx and a usable response.

Case results are four-state: `PASS`, `FAIL`, `INCONCLUSIVE` (no capability
verdict — no HTTP response, or a read error / timeout before completion),
`NOT_RUN` (gated behind a non-`PASS` `basic` case). Each case also declares an
intent: `positive`, `negative`, or `probe`. Negative cases pass when the
request is rejected with a 4xx (except 408/429) and a top-level `error` object.
The exit code is 0 only when every case is `PASS`. The `-o report.json` carries
per-case `intent`, `verdict`, `support` and an `evidence` array with each
exchange's request, HTTP status, finish/terminal marker, raw usage and
`usage_issues`, error object, timing and raw response.

#### Chat Completions (`--api-format chat`, `POST /v1/chat/completions`)

| Case | Feature under test | Assertion |
|---|---|---|
| `chat:basic` | Chat Completions supported | returns an assistant message |
| `chat:system-message` | system message | accepted and followed |
| `chat:multiturn` | multi-turn history | two-turn conversation: recalls `ALPHA-7` from assistant history in the follow-up turn |
| `chat:response_format` | `response_format` (`json_object`) | accepted and content is JSON |
| `chat:seed` | `seed` param | accepted (2xx + output) |
| `chat:tool-call` | custom function tools, full round trip | calls `get_weather` with `location: "Shanghai"`, returns the receipt with the real call ID, final answer is `RCPT_91` |
| `chat:multi-tool` | multiple tool calls + distinct receipts | calls `get_weather` for Shanghai and Beijing with distinct IDs, returns both receipts with their matching call IDs, final answer contains both |
| `chat:thinking-tool-call` | thinking mode tool history closure | explicit `thinking.enabled`; response carries `reasoning_content`, closure replays it with the tool result, final answer is `RCPT_91` |
| `chat:stream-usage` | completion marker + usage | `[DONE]`/`finish_reason` observed; usage fields present and consistent |
| `chat:truncation` | output budget truncation | a 32-token cap on a long list ends with `finish_reason: "length"` |
| `chat:auth-invalid` | invalid API key | rejected (4xx + error object) |
| `chat:auth-missing` | missing auth header | rejected (4xx + error object) |
| `chat:missing-model` | missing `model` | rejected (4xx + error object) |
| `chat:missing-required` | missing `messages` | rejected (4xx + error object) |
| `chat:invalid-param` | negative `max_completion_tokens` | rejected (4xx + error object) |
| `chat:missing-tool-output` | assistant `tool_calls` without a following tool result | rejected (4xx + error object) |
| `chat:orphan-tool-output` | `tool` message with no matching `tool_call_id` | rejected (4xx + error object) |

#### Responses API (`--api-format responses`, `POST /responses`)

| Case | Feature under test | Assertion |
|---|---|---|
| `responses:basic` | Responses API supported | returns output text |
| `responses:instructions` | `instructions` param | accepted and followed |
| `responses:multiturn` | multi-turn history | two-turn conversation: recalls `ALPHA-7` from assistant history in the follow-up turn |
| `responses:reasoning` | `reasoning.effort` / `reasoning.summary` | accepted (2xx + output) |
| `responses:text.format` | `text.format` (`json_schema`) | accepted and output is schema-conformant JSON |
| `responses:text.verbosity` | `text.verbosity` param | accepted (2xx + output) |
| `responses:prompt_cache_key` | `prompt_cache_key` param | accepted |
| `responses:tool-call` | custom function tools, full round trip | calls `get_weather` with `location: "Shanghai"`, returns `function_call_output` with the real `call_id`, final answer is `RCPT_91` |
| `responses:multi-tool` | multiple function calls + distinct receipts | two `function_call` items for Shanghai and Beijing with distinct `call_id`s, both outputs returned by `call_id`, final answer contains both receipts |
| `responses:thinking-tool-call` | reasoning mode tool history closure | `reasoning.effort: high`; response carries a reasoning item, closure replays it with `function_call_output`, final answer is `RCPT_91` |
| `responses:stream-usage` | completion marker + usage | `response.completed` observed; `input_tokens`/`output_tokens` present |
| `responses:truncation` | output budget truncation | a 32-token cap on a long list ends with status `incomplete` (`response.incomplete` streamed) |
| `responses:auth-invalid` | invalid API key | rejected (4xx + error object) |
| `responses:auth-missing` | missing auth header | rejected (4xx + error object) |
| `responses:missing-model` | missing `model` | rejected (4xx + error object) |
| `responses:missing-required` | missing `input` | rejected (4xx + error object) |
| `responses:invalid-param` | negative `max_output_tokens` | rejected (4xx + error object) |
| `responses:missing-tool-output` | `function_call` without a matching `function_call_output` | rejected (4xx + error object) |
| `responses:orphan-tool-output` | `function_call_output` with no matching `function_call` | rejected (4xx + error object) |

#### Anthropic Messages API (`--api-format messages`, `POST /v1/messages`)

| Case | Feature under test | Assertion |
|---|---|---|
| `messages:basic` | Messages API supported | returns a text content block |
| `messages:system` | top-level `system` param | accepted and followed |
| `messages:multiturn` | multi-turn history | two-turn conversation: recalls `ALPHA-7` from assistant history in the follow-up turn |
| `messages:thinking` | `thinking` (extended thinking) | accepted (2xx + output) |
| `messages:cache_control` | `cache_control` on system blocks | accepted |
| `messages:tool-use` | custom function tools, full round trip | calls `get_weather` with `location: "Shanghai"`, returns `tool_result` with the real `tool_use` ID, final answer is `RCPT_91` |
| `messages:multi-tool` | multiple `tool_use` blocks + distinct receipts | two `tool_use` blocks for Shanghai and Beijing with distinct IDs, both `tool_result` blocks returned by ID, final answer contains both receipts |
| `messages:thinking-tool-use` | thinking blocks with tool history closure | explicit `thinking.enabled`; response carries a thinking block, closure replays it with `tool_result`, final answer is `RCPT_91` |
| `messages:stream-usage` | completion marker + usage | `message_stop` observed; `input_tokens`/`output_tokens` present (merged across `message_start`/`message_delta`) |
| `messages:truncation` | output budget truncation | a 32-token cap on a long list ends with `stop_reason: "max_tokens"` |
| `messages:auth-invalid` | invalid API key | rejected (4xx + error object) |
| `messages:auth-missing` | missing API key | rejected (4xx + error object) |
| `messages:missing-model` | missing `model` | rejected (4xx + error object) |
| `messages:missing-required` | missing `messages` | rejected (4xx + error object) |
| `messages:invalid-param` | negative `max_tokens` | rejected (4xx + error object) |
| `messages:missing-tool-output` | `tool_use` block without a following `tool_result` | rejected (4xx + error object) |
| `messages:orphan-tool-output` | `tool_result` with no matching `tool_use` | rejected (4xx + error object) |

Tool cases use a custom `function` tool (`get_weather`) rather than built-in tools, so they work against any compatible endpoint.

#### Probe matrix and baseline profiles

The probe matrix (208 cases, intent `probe`) checks common parameter boundaries,
model-capability parameters, and inline-image vision behavior without
hard-coding model-specific ranges. It is opt-in: a default `compatibility` run
does **not** include probes. Probes run when `--profile` is set or when one is
selected explicitly (e.g. `compatibility chat:probe-temperature-0`). Without a
profile they are observation-only: verdict `INCONCLUSIVE`, detail
`observed accepted (HTTP 200)` / `observed rejected (HTTP 400, error present)`,
evidence recorded. Vision probes use inline base64 fixtures (240×120 PNG/JPEG/
GIF/WebP with three red squares; no external URLs or Files API) and 256-token
caps with thinking-off controls.

| Format | Probes |
|---|---|
| chat (72) | **sampling (19):** `temperature` 0 / 2 / -0.1 / 2.1, `top_p` 0 / 1 / 1.1 / 0.5, `stop` 16 / 17 / single string, `logprobs` 0 / 20 / 21 (records `logprobs_present`), `max_completion_tokens: 0`, `stream_options` without `stream`, invalid `stream` type, `max_tokens` 393216 / 393217. **capability (39):** `reasoning_effort` none / low / high / max / minimal / medium / xhigh / ultra / invalid, `thinking` disabled / enabled / default, thinking with a small output budget (records `reasoning_present` and `budget_exhausted`), reasoning history with tools (present / missing `reasoning_content`) and without tools, tool history continuation (completed tool exchange mid-history + follow-up turn), `tool_choice` none / required / named, tool name 128 / 129 / invalid / duplicate, tool schema empty / `strict` (forced tool call; records `tool_args_schema_ok`), multi-tool, thinking+tools, `response_format` json_object / json_schema / invalid, JSON escape assertion (records `json_escape_ok`), official `max_tokens` 0 / -1 (`probe-max-tokens-field-*`), `user_id` 512 / 513 / invalid, `frequency_penalty` / `presence_penalty`. **vision (14):** PNG / JPEG / GIF / WebP data URLs, `detail` low / high / auto / invalid, MIME mismatch (PNG as image/jpeg), `file_data` inline image, two images, corrupt data, image in system / assistant roles |
| responses (81) | **sampling (10):** `temperature` 0 / 2 / -0.1 / 2.1, `top_p` 0 / 1 / 1.1 / 0.5, invalid `stream` type, `max_output_tokens: 0`. **capability (55):** `reasoning.effort` none / low / high / max / minimal / medium / xhigh / ultra / invalid, `reasoning.summary` auto, default reasoning, thinking with a small output budget (records `reasoning_present` and `budget_exhausted`), `text.format` text / json_object / json_schema / invalid, JSON escape assertion (records `json_escape_ok`), `text.verbosity` low, `top_logprobs` 0 / 20 / 21, `max_output_tokens: -1`, `tool_choice` none / required / named, tool name 128 / 129 / invalid / duplicate, multi-tool, thinking+required tool, reasoning history with tools (present / missing item) and without tools, tool history continuation (completed function call exchange mid-history + follow-up turn), custom `apply_patch` / unknown custom, builtin `web_search`, 14 protocol-compat fields (`previous_response_id`, `conversation`, `metadata`, `include`, `prompt`, `truncation`, `service_tier`, `safety_identifier`, `prompt_cache_key`, `prompt_cache_retention`, `context_management`, `stream_options`, `parallel_tool_calls`, `max_tool_calls`), `user` 512 / 513 / invalid. **vision (16):** PNG / JPEG / GIF / WebP `input_image`, `detail` low / high / auto / invalid, `developer` role, MIME mismatch, missing source, two sources, two images, corrupt data, image in system / assistant roles |
| messages (55) | **sampling (15):** `temperature` 0 / 1 / -0.1 / 1.1 / 2 / 2.1, `top_p` 0 / 1 / 1.1 / 0.5, `stop_sequences` 16 / 17 / 1, invalid `stream` type, `max_tokens: 0`. **capability (31):** `thinking` disabled / enabled / default / `budget_tokens` ignored, thinking with a small output budget (records `reasoning_present` and `budget_exhausted`), `output_config.effort` low / high / max / minimal / medium / xhigh / ultra / invalid, `tool_choice` none / any / named, thinking+any tool, thinking history with tools (present / missing block) and without tools, tool history continuation (completed tool_use/tool_result exchange mid-history + follow-up turn), `disable_parallel_tool_use`, tool `cache_control`, compat fields (`container`, `mcp_servers`, `service_tier`, `top_k`, `metadata.user_id` valid / invalid / other), `max_tokens: -1`. **vision (9):** PNG / JPEG / GIF / WebP base64 sources, MIME mismatch, two images, corrupt data, image in system / assistant roles |

Capability and vision probes record deterministic facts on 2xx responses:
`reasoning_present` (chat `reasoning_content`, responses reasoning item,
messages thinking block), `tool_call_present` (any tool call / `tool_use`
block), `budget_exhausted` (the thinking-budget probe ended in the protocol's
truncated terminal state), `json_escape_ok` (JSON-mode quotes, backslash,
newline and unicode survive parsing), `tool_args_schema_ok` (the strict-mode
tool call arguments match the record schema), and `image_answer_ok` (vision positive
probes: the
model's JSON answer `{"red_squares": N}` matches 3 for one image or 6 for two
images; bare integers also accepted). Rejected responses carry no facts.

Generate a baseline profile by running the probes against the baseline
(`-o` is required; the config must have exactly one model; a per-format
non-streamed `basic` preflight must pass first; the file is not written if any
probe is inconclusive/unexpected; existing files need `--force`):

```bash
./llm-api-test profile -c baseline.yaml -o profiles/deepseek-v4.1-flash.yaml
# review the snapshot, then set reviewed: YYYY-MM-DD in the file
./llm-api-test compatibility -c supplier.yaml --profile profiles/deepseek-v4.1-flash.yaml
```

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
  responses:probe-reasoning-effort-high:
    outcome: accepted
    http_status: 200
    facts:
      reasoning_present: "true"
```

`compatibility --profile <file>` refuses an unreviewed profile (exit 2),
judges each probe against the snapshot (`PASS` when outcome and recorded facts
match, `FAIL` on a mismatch or unexpected HTTP outcome, `INCONCLUSIVE` on
transport/timeout/408/429, `NOT_RUN` `probe not in profile` when the profile
has no entry), prints `profile: <model> (reviewed <date>)` in the header, and
adds profile metadata to the `-o` JSON report. When `profile.model` differs
from a configured model (supplier deployment names often differ, e.g.
`deepseek-v4-flash`), the text report prints a `warning: profile model ...
does not match configured model ...` line and continues; the JSON report
records both names. Probes can be generated from a baseline once and reused
for every supplier of the same model.

```bash
# all cases across all API formats (default --api-format all)
./llm-api-test compatibility

# only one API format
./llm-api-test compatibility --api-format chat

# subset selection
./llm-api-test compatibility chat:seed            # one exact test
./llm-api-test compatibility seed                 # every test named seed
./llm-api-test compatibility chat                 # all chat tests

# generate a baseline profile from the probe matrix, then judge a supplier against it
./llm-api-test profile -c baseline.yaml -o profiles/model.yaml
./llm-api-test compatibility --profile profiles/model.yaml

# list available tests, grouped by API format
./llm-api-test list
./llm-api-test list --api-format chat
```

#### Output

Compatibility output is grouped by API format, with a header showing the endpoint and model:

```
base_url: https://api.openai.com/v1  model: gpt-4o-mini
OpenAI Chat Completions (POST /v1/chat/completions) Compatibility

  chat:basic              PASS  assistant message present
  chat:system-message     PASS  system message followed
  chat:multiturn          PASS  assistant history recalled in follow-up turn
  chat:response_format    PASS  JSON response
  chat:seed               PASS  seed accepted
  chat:tool-call          PASS  tool call arguments match; closure returned receipt
  chat:stream-usage       PASS  completion marker finish_reason+DONE observed; usage consistent
  chat:truncation         PASS  truncated output ends with finish_reason=length
  chat:auth-invalid       PASS  rejected as expected (HTTP 401, error present)
```

Failures print the reason instead of the pass detail:

```
  chat:response_format    FAIL  request failed: HTTP 400: {"error":...}
```

### Quality sanity

The `sanity` command runs the frozen `sanity-v1` set: 18 deterministic short
questions, three in each of six domains named by the supplier onboarding
standard — arithmetic, logic, code, SQL, extraction, and instruction
following. It is a smoke check of basic output quality, not a benchmark or
leaderboard. Every question runs against each selected API format and model
as a non-streamed request with thinking disabled (`reasoning_effort` none /
`reasoning.effort` none / messages `thinking: disabled`) and a 2048-token cap.
Scalar answers are compared after trimming whitespace; JSON answers are parsed
and compared structurally. All 18 must pass (exit 0); any failure exits 1 and
lists the expected vs. actual answer.

```bash
# all three formats by default
./llm-api-test sanity

# one format only
./llm-api-test sanity --api-format chat

# machine-readable report with per-question evidence
./llm-api-test sanity --api-format all -o sanity.json
```

Output is grouped by API format and model:

```
base_url: https://api.openai.com/v1  model: gpt-4o-mini
OpenAI Chat Completions (POST /v1/chat/completions) Sanity (sanity-v1)

  sanity:arithmetic-01  arithmetic   PASS
  sanity:arithmetic-02  arithmetic   PASS
  ...
  sanity: 18/18 PASS
  domains: arithmetic 3/3  logic 3/3  code 3/3  sql 3/3  extraction 3/3  instruction 3/3
```

### Parameter semantics

The opt-in `semantics` command runs the `semantics-v1` observation suite
against each selected format and model as non-streamed requests. It records
facts only — semantic behavior is **not** a pass/fail admission gate, and the
suite is separate from the compatibility profile matrix:

```bash
./llm-api-test semantics                                 # all three formats
./llm-api-test semantics --api-format chat -o semantics.json
```

Per format/model it sends 13 requests:

- **reasoning effort**: the same multi-part arithmetic prompt (answer pinned
  at `5268`) with low and high effort (`reasoning_effort` / `reasoning.effort`
  / messages `thinking.enabled` + `output_config.effort`). Facts: answer
  correctness, output/reasoning tokens (`completion_tokens_details.reasoning_tokens`,
  `output_tokens_details.reasoning_tokens` or `thinking_tokens`), and whether
  high effort produced more/same/less output and reasoning tokens.
- **sampling**: a random-word prompt with temperature 0 × 3 (consistency),
  temperature 1 × 4 (diversity), and temperature 1 + `top_p: 0.01` × 4
  (collapse). Facts: distinct-answer counts and booleans (`temp0_consistent`,
  `temp_high_varies`, `top_p_low_consistent`); thinking is disabled for the
  sampling requests.

Example output:

```
  chat:semantics  (semantics-v1, observation-only)
    reasoning: low answer_ok=true tokens=100 reasoning=97; high answer_ok=true tokens=151 reasoning=148; high_effort reasoning=more output=more
    temperature: temp0 consistent=true distinct=1/3; temp_high varies=true distinct=3/4
    top_p: low consistent=false distinct=2/4
    failed: 0/13
    elapsed: 6.2s
```

`-o semantics.json` writes `[]SemanticsJSONReport` (`suite: "semantics-v1"`,
per-call evidence, `facts`, `failed`). The command exits 1 only when a request
fails (transport/non-2xx); semantic facts never fail the run.

### Benchmarks

The `latency` and `throughput` commands run `iterations` waves of
`concurrency` parallel streamed requests and report percentiles
(p50/p90/p95/p99/min/max).

```bash
# latency benchmark (prompt: "Reply with exactly the word: pong")
./llm-api-test latency

# throughput benchmark (long, thorough prompt)
./llm-api-test throughput

# three-scenario latency measurement: 20 x 1 serial per scenario per format
./llm-api-test latency --scenario all --api-format all --reasoning-effort none --fresh-connection

# only Chat Completions; custom iterations/concurrency
./llm-api-test throughput --api-format chat --iterations 10 --concurrency 5

# long-context tier run: ~8k-token filler prompt, output capped at ~1/100
./llm-api-test throughput --input-tokens 8000 --max-output-tokens 80

# opt-in reasoning-load benchmark (multi-part prompt with pinned answer check)
./llm-api-test throughput --scenario reasoning --api-format chat --reasoning-effort high
```

These flags shape the load:

- `--input-tokens N` replaces the built-in prompt with a deterministic filler
  prompt of about N tokens (English ≈ 1.33 tokens per word). The provider's
  `usage` reports the real input size; the report labels the run
  `filler:<N>`. This backs long-context tier runs that mirror a vendor
  benchmark's fixed input sizes.
- `--prompt-salt` (with `--input-tokens`) prepends a fresh random nonce to
  every request's filler prompt, so no two requests share a prefix and the
  provider's prefix cache cannot serve any of the input; the run is labeled
  `filler+salt:<N>`. Use it for uncached-traffic measurements: throttle and
  capacity probes, or cache-claim verification, where a warm prefix would
  flatter the numbers.
- `--max-output-tokens M` caps generation per request (default 4096). Combined
  with `--input-tokens` it pins a fixed input:output ratio (e.g. 100:1).
- `--reasoning-effort E` passes a reasoning-effort value to reasoning-capable
  formats (chat `reasoning_effort`, responses `reasoning.effort`), and `none`
  sends `thinking: {"type": "disabled"}` for messages; empty leaves the
  provider default. `none` disables thinking on reasoning models — needed for
  tier runs, because reasoning tokens otherwise consume the whole output cap
  and no answer is produced.
- `--scenario <name>` (latency and throughput) runs a deterministic scenario
  suite instead of the default prompt: `short` (short input, integer answer),
  `long-input` (180-line reference prefix + the short task), `long-output`
  (JSON array 1..100), or `all`. Each sample varies its task text, and every
  response is checked against the expected answer (`Assertion:
  passed/checked`; an assertion failure exits 1). Scenario runs default to
  20 iterations × 1 concurrency (serial) per scenario per format for latency
  and 3 × 1 for throughput unless `--iterations` / `--concurrency` are passed.
  `--scenario` cannot be combined with `--input-tokens`, `--prompt-salt`, or
  rate mode (`--rps`/`--duration`). The opt-in `reasoning` scenario is a
  multi-part arithmetic workload that invites extended reasoning (pinned
  answer check); it is **not** included in `all` and costs more per sample —
  pair it with `--reasoning-effort high` where supported.
  `latency --scenario gate` instead runs the supplier-onboarding TTFT gate
  scenario described below.
- `--fresh-connection` opens a new connection per request (keep-alive reuse
  disabled, HTTP/2 multiplexing off) so each request pays its own TCP/TLS
  setup; recorded in the report as `fresh_connection: true`. Default runs
  reuse keep-alive connections.

A **rate-controlled mode** (`--rps N --duration T`) turns either benchmark
into a sustained-load capacity run: requests are offered at N/s in open loop
(ticks do not wait for completions) for T, with in-flight capped at
`--max-in-flight` (default 1024; ticks above the cap are counted as *shed*
instead of silently throttling the offered load). The report adds
offered/achieved rate, sent/shed/completed, HTTP 429/5xx tallies, and the
in-flight distribution; requests still running when the drain budget expires
are counted as *incomplete*.

```bash
# sustained 20 req/s for 3 minutes (RPM-style capacity check)
./llm-api-test latency --rps 20 --duration 3m --input-tokens 1000 --max-output-tokens 10 --reasoning-effort none
```

A **TTFT gate scenario** (`latency --scenario gate`) implements the supplier
onboarding standard's TTFT gate (appendix A.5.1/A.5.2): six input-length tiers
(`lt6k`, `6-16k`, `16-32k`, `32-64k`, `64-128k`, `128-256k`) with thinking off,
output capped at 1000 (`max_tokens` for chat/messages, `max_output_tokens` for
responses), a shared cached prefix plus a short unique tail per request, a
warmup phase at target rate (discarded), then a steady phase until >=100 valid
samples and >=5 minutes. Per-tier defaults (sample input, RPM, in-flight cap,
timeout, warmup and cap) follow A.5.2; `--declared-context`, `--declared-tpm`,
`--declared-rpm`, `--declared-concurrency` apply the supplier-limit
adjustments, and `--p99` runs each tier to >=300 valid samples for P99
judgment. Cache-hit stability, completion-token p50 and valid-sample rules
decide PASS/FAIL/INCONCLUSIVE/N/A per tier against the A.5.1 standard-minimum
thresholds; `-o` writes a `GateJSONReport` array. This is a long run (tens of
minutes per tier at the default rates).

```bash
# TTFT gate for one tier (supplier declared 128K context, 1M TPM)
./llm-api-test latency --scenario gate --api-format chat --tier lt6k \
  --declared-context 128000 --declared-tpm 1000000
```

Both default to `--api-format chat` and run one format per invocation: the
formats are separate endpoints (often separate translation paths on a proxy),
so each one you add multiplies the run rather than refining a single number.
`--api-format all` adds responses and messages, at 3x the requests.

- `latency` reports TTFB/TTFT/Total;
- `throughput` additionally reports TPOT, TPS, token counts, input tok/s, and
  observed cache reads (all from `usage`; streamed requests ask for it via
  `stream_options.include_usage`).

TTFB is the first response body byte; TTFT is the first **content** text delta
on all three protocols (chat `content`, responses `response.output_text.delta`,
messages `text_delta` — reasoning/thinking deltas are excluded). Failed
requests stay in the timing denominators: any TTFB/TTFT/Total they already
observed (e.g. a mid-stream cut) is kept, and `Valid: TTFB/TTFT/Total
observed/total` shows missing observations. `Slow:` counts valid TTFT
observations over 5s / 10s / 20s with both the valid-TTFT and all-requests
denominators. Percentiles are nearest-rank (p50/p90/p95/p99). Requests reuse
keep-alive connections unless `--fresh-connection` is set.

With `--no-stream`, TTFB/TTFT/TPOT are omitted (they require streaming) and `throughput` falls back to tokens/s from usage.

Benchmark requests cap generation at `--max-output-tokens` (default 4096; `max_completion_tokens` for chat, `max_output_tokens` for responses, `max_tokens` for messages) so a thorough prompt cannot run unbounded; the benchmark context timeout (120s per wave request across all formats × models × scenarios, minimum 10 minutes) is the backstop. While a benchmark runs, a live status line is printed to stderr (`[benchmark] elapsed 5s, 3/10 requests completed`) and cleared when the report prints.

#### Output

Latency mode:

```
base_url: https://api.openai.com/v1  model: gpt-4o-mini
iterations=10  concurrency=5  prompt=pong

  chat:benchmark  (10 iters x 5 concurrency = 50 requests)
    TTFB:  p50=180ms p90=310ms p95=410ms p99=590ms min=120ms max=620ms
    TTFT:  p50=210ms p90=340ms p95=450ms p99=620ms min=150ms max=680ms
    Total: p50=380ms p90=520ms p95=620ms p99=890ms min=250ms max=950ms
    Valid: TTFB 50/50  TTFT 50/50  Total 50/50
    Slow: >5s 0/50 (all 50)  >10s 0/50 (all 50)  >20s 0/50 (all 50)
    RPS:    11.9 req/s
    Failed: 0/50
    Elapsed: 4.2s
```

Throughput mode adds TPOT/TPS/Tokens/Output and the usage-derived input and
cache lines:

```
  chat:benchmark  (10 iters x 5 concurrency = 50 requests)
    TTFB:  p50=180ms p90=310ms p95=410ms p99=590ms min=120ms max=620ms
    TTFT:  p50=210ms p90=340ms p95=450ms p99=620ms min=150ms max=680ms
    Total: p50=1.2s p90=1.8s p95=2.1s p99=2.8s min=900ms max=3.1s
    TPOT:  p50=18.5ms p90=22.0ms p95=24.2ms p99=32.1ms min=12.0ms max=38.5ms
    TPS:   p50=54.0  p90=45.5  p95=41.0  p99=31.0  min=26.0  max=83.0 tok/s
    Tokens: completion p50=52 p90=56 p95=58 p99=64  prompt p50=15 p90=15 p95=15 p99=15
    Output: avg_content=234 bytes  avg_chunks=52
    Input:  1234.5 tok/s (from usage)
    Cache:  4970/5030 prompt tokens (98.8%) read from cache
    RPS:    11.9 req/s
    Failed: 0/50
    Elapsed: 15.2s
```

`-o report.json` writes machine-readable JSON reports (one object per model/format/scenario run), including a per-request array (`requests[]`) with the vendor-comparable per-request figures (tpot_ms, otps, token counts, cache reads, `started_at`, `answer_ok`) plus the failure-aware fields (`valid`, `slow`, `assertion`, `started_at`/`finished_at`, `scenario`, `fresh_connection`) so percentile and SLO math can be recomputed from the raw data; see `docs/design.md` for the schema.

The `Conn:` line summarizes connection reuse from `httptrace`: how many requests reused an existing connection, opened a new one, or were retried by net/http (for example after a silently stale idle connection). Each JSON request carries a `conn` object (`attempts`, `reused`, `new`, `was_idle`, `idle_ms`, `retried`); the report adds aggregate `conn_turns`/`conn_reused`/`conn_new`/`conn_retried`. With `--fresh-connection` every request opens a new connection (`reused 0/...`).

### Cache hit rate

The `cache` command measures whether prompt caching actually works end-to-end,
in three designs:

- **session** (default): a realistic agent session — a stable prefix (system
  prompt + tool definitions) plus a conversation history that grows one turn
  at a time (chat automatic cache, responses automatic cache, messages
  `cache_control: ephemeral` breakpoints). Non-streamed.
- **groups** (`--design groups`): a controlled cold/warm A/B measurement —
  `--groups` independent groups (default 8) × 4 phases (`prewarm`, `warm1`,
  `cold`, `warm2`) = 32 streamed requests per format, 96 across three formats.
  Each group has a unique random warm prefix and a unique cold prefix (140
  inventory lines + `Return exactly CACHE_OK.`); even groups run
  `prewarm → warm1 → cold → warm2`, odd groups `prewarm → cold → warm1 →
  warm2`; the command waits `--cache-wait` (default 3s) after each `prewarm`.
  Responses are asserted to be exactly `CACHE_OK` (assertion failures exit 1).
- **ttl** (`--design ttl`): an optional cache-expiry probe — prewarm one
  prefix, confirm a warm hit after `--cache-wait`, wait `--ttl-wait` with no
  requests for that prefix, then resend the identical prompt. Verdict is
  `cache expired` (warm hit confirmed and the after-wait request reports
  `cached=0`), `cache retained` (still cached after the wait), or
  `inconclusive` (warm hit missing, hit field missing, probe error, or
  context cancelled). Exit 0 only for `cache expired`; retained/inconclusive
  exits 1.

```bash
./llm-api-test cache                        # session design, chat (default)
./llm-api-test cache --api-format all       # chat + responses + messages sessions
./llm-api-test cache --turns 5              # shorter session
./llm-api-test cache --design groups        # controlled groups design (8 groups)
./llm-api-test cache --design groups --api-format all --groups 8 --cache-wait 3s --reasoning-effort none
./llm-api-test cache --design ttl --ttl-wait 5m --api-format all --reasoning-effort none  # expiry probe past a 5m TTL
./llm-api-test cache --api-format messages --messages-total-input exclusive  # confirm messages total-input semantics
```

- **Field accounting**: a cache field present with value 0 counts as observed;
  an absent field is missing (counted, never treated as 0 hits). Reports show
  `Hit fields: observed N, missing M` (session) or per-phase
  `hit_field_observed` / `hit_field_missing` (groups). A session whose warm
  turns never report a hit field is `inconclusive`, not `no cache observed`.
- **Total-input contract**: chat/responses report inclusive input counts
  automatically. For messages, `--messages-total-input` defaults to
  `unconfirmed` — no token coverage / token-weighted rates are reported (raw
  input/cached/written tokens and request-level hit rate still are). Pass
  `exclusive` (`total = input_tokens + cache_read + cache_creation`) or
  `inclusive` (`total = input_tokens`) once the endpoint's semantics are
  confirmed. Reports carry `total_input_contract`.
- **Groups report** (per format/model): per-phase requests, hit observed/miss,
  hit requests, request hit rate, token coverage (when the contract is known),
  and TTFB/TTFT/Total summaries; `Warm-vs-cold TTFT` median over groups where
  warm1, cold and warm2 all have a TTFT; `Cold pollution` count (cold-phase
  probes reporting cache hits — not a clean cold baseline); `Assertion`
  passed/checked; verdict `cache observed` (any warm hit), `no cache observed`
  (warm hit field observed, no hits), or `inconclusive` (no warm hit field
  observed).
- **Session report**: per-turn raw tokens, observed/missing counts, cold-turn
  hit flag (turn 1 with cached tokens: the fixed prefix may already be warm
  from a prior run), request-level hit rate over observed warm turns, and
  token-weighted session/warm rates when the contract is known. Verdict adds
  `inconclusive` when no warm turn reports a hit field.
- **`--reasoning-effort E`** is passed to chat (`reasoning_effort`) /
  responses (`reasoning.effort`); `none` sends `thinking: {"type": "disabled"}`
  for messages. Default leaves the provider default; pass `none` to mirror the
  reference package's thinking-disabled cache measurement.
- **TTL report** (per format/model): the three probe rows (phase, input,
  cached, write, hit observed, assert, total), verdict, reasons, failed count,
  elapsed; `-o` JSON `design: "ttl"` with `cache_wait_ms`/`ttl_wait_ms` and
  probe details. `--ttl-wait` is required and must be positive for
  `--design ttl`.
- `--no-stream` is rejected for all designs: sessions are always non-streamed,
  groups and ttl probes always streamed.
- `--turns` applies only to `--design session`; `--groups` only to
  `--design groups`; `--ttl-wait` only to `--design ttl`; `--cache-wait`
  applies to groups (after each prewarm) and ttl (before the warm
  confirmation) (using design-specific flags with the wrong design exits 2).

Example groups output:

```
  chat:cache-groups  (8 groups x 4 phases = 32 requests, streamed)
    Total input contract: inclusive
    Phase    reqs  hit obs/miss  hits  req hit%  token cov  TTFT p50  Total p50
    prewarm  8     8/0           0     0.0%      0.0%       1.1s      1.2s
    warm1    8     8/0           8     100.0%    98.8%      220ms     300ms
    cold     8     8/0           0     0.0%      0.0%       1.2s      1.3s
    warm2    8     8/0           8     100.0%    98.8%      210ms     290ms
    Warm-vs-cold TTFT: median -980ms over 8/8 paired groups
    Cold pollution: 0
    Assertion: 32/32
    Verdict: cache observed
    Failed: 0/32
```

### Soak (long-duration stability)

The `soak` command keeps sending streamed requests over a long stretch of
real time (default 1 hour) and classifies every failure, to surface gateway
and proxy stability problems that short runs miss: mid-stream cuts, silent
stalls, sustained-load 5xx/429s, and latency drift.

```bash
# one hour, one turn every 30s (chat by default)
./llm-api-test soak -c config.astraflow.yaml

# the Anthropic-style path (own session, so its own hour)
./llm-api-test soak -c config.astraflow.yaml --api-format messages

# shorter probe run: 10 minutes, faster cadence
./llm-api-test soak -c config.astraflow.yaml --duration 10m --interval 15s

# continuous interaction only (no idle probes)
./llm-api-test soak --idle-gaps ""
```

- Turns are independent short streamed requests (a long-generation turn runs
  every 10th by default via `--long-every`). A failed turn does not abort the
  session — the next turn shows whether the failure was transient.
- **Idle probes** (default `--idle-gaps 1m,5m,10m`, spread evenly across the
  run) pause traffic for the given stretches, then report the first turn
  after the gap. A proxy that kills idle keep-alive connections shows up as a
  failure or latency spike on resume. The soak client holds idle connections
  for hours so the default 90s client-side reap does not mask the proxy's own
  timeout.
- **Stall watchdog**: a stream that produces no event for `--stall` (default
  60s) is torn down and reported as `stall`.
- **Connection observability** (`httptrace`): every turn records `GotConn`
  events. The report shows `conn: reused X/N turns, new Y, retried Z` and each
  idle-probe/failure entry carries connection detail (e.g. `conn reused idle
  10m`, `conn new`, `conn retried (2 attempts idle 10m)`) — exposing the
  stale-connection retries net/http would otherwise heal silently. JSON adds
  aggregate `conn_*` fields and per-probe/failure `conn` (`attempts`, `reused`,
  `new`, `was_idle`, `idle_ms`, `retried`).
- Every failure is classified: `conn` (connection reset/refused),
  `timeout`, `stall`, `dropped` (stream ended before its completion marker),
  `http-429`, `http-5xx`, `http-4xx`, `other`. The report shows per-class
  tallies, a failure timeline with timestamps, idle-probe results, and
  latency per time bucket (drift detection).

Report and exit-code conventions match the other commands: `-o report.json`
writes JSON (one object per model/format), and any failed turn exits `1`.

## Acceptance report export

`report` combines machine-readable reports written by `-o` into a deterministic
acceptance package for the onboarding standard (E-4/E-5 deliverables). It does
not send requests itself and never overwrites an existing work directory.

```bash
./llm-api-test report --out-dir acceptance/run1 \
  --supplier Acme --channel acme-main \
  --baseline baseline-compat.json \
  compat.json sanity.json gate.json cache.json
```

- `--out-dir` is required and must not exist (each run/retest uses a new work
  directory).
- positional inputs are any reports produced by `-o`; the report type
  (`compatibility`, `sanity`, `semantics`, `benchmark`, `cache-session`,
  `cache-groups`, `cache-ttl`, `gate`, `soak`) is detected automatically.
- `--baseline` (repeatable) accepts baseline reports for comparison; compat and
  sanity cases are matched by format + case ID and marked `PASS`/`FAIL` or
  `NO_BASELINE`/`基线共有` in the diff table.
- output:
  - `scorecard.json` — deterministic per-run summary (compat pass/fail/probe
    counts, sanity domains, semantics observations, gate/cache/soak/benchmark
    totals and findings; cache TTL retained/inconclusive counts in
    `cache_ttl_not_expired`)
  - `report.md` — E-5 admission report draft with the standard sections
    (test object/frozen config, time window, compatibility/sanity/gate/cache/
    benchmark/soak tables, missing/incomparable markers, diff summary,
    evidence index); incomplete declarations/commitments/billing stay marked
    for manual completion
  - `decision-record.md` — E-6 decision-record draft with per-entry
    preliminary conclusions (P1/P2 counts, gate/cache facts, baseline-shared
    notes) and manual-confirmation placeholders for final decision/signatures
  - `diffs.csv` — E-4 diff/remediation table (case ID, protocol, baseline vs
    supplier result, difference, P1/P2 priority, impact, remediation,
    acceptance condition, status, evidence path)
  - `evidence/layers/` — sanitized copies of the input reports plus the
    scorecard
  - `evidence/requests/` — per-case sanitized request/response/SSE evidence
  - `evidence/diffs/diffs.csv` — copy of the remediation table
  - `evidence/manifest.json` — sorted file list with byte sizes and SHA256
  - `evidence.zip` — deterministic ZIP of the deliverables and `evidence/`
    (sorted entries, fixed mtime = package time); packaging refuses any file
    that still matches a credential-like pattern
  - `evidence.zip.sha256` — `sha256sum`-compatible checksum of `evidence.zip`
- `cache-ttl` verdicts other than `cache expired` produce a P1 row
  (`cache:ttl:<format>:<model>`); `semantics` input is observation-only and
  never produces diff rows.
- sanitization redacts credential-like JSON keys (`api_key`, `authorization`,
  `x-api-key`, ...), `Bearer` tokens, `sk-...` tokens and URL credentials/query
  secrets before anything enters the package; report/decision markdown and
  supplier/channel metadata are sanitized too.

## Project layout

```
cmd/llm-api-test/main.go     # entrypoint
internal/cmd/                # cobra CLI: compatibility / sanity / semantics / latency / throughput / cache / soak / report / list
internal/chat/               # Chat Completions format: client, cases, benchmark
internal/responses/          # Responses format: client, cases, benchmark
internal/messages/           # Anthropic Messages format: client, cases, benchmark
internal/openai/             # shared OpenAI HTTP plumbing (used by chat + responses)
internal/registry/           # shared types: Format, CompatCase, BenchmarkCase, Metrics
internal/runner/             # format-agnostic runner: RunCompat, RunBenchmark, reports
internal/report/             # acceptance package export: sanitize, scorecard, E-4 CSV, manifest, ZIP
internal/guard/              # per-run request/timeout/output/cost guardrails
internal/cases/              # shared helpers: Pass/Fail, MustJSON, benchmark prompts
internal/config/             # config.yaml + env overrides + contract-review gate
internal/httpx/              # HTTP debug dump helpers
internal/sse/                # minimal SSE event parser
docs/design.md               # detailed design spec (CLI, JSON report schema)
config.example.yaml          # sample config
```

## Adding a compatibility case

1. Create a file in the format package (e.g. `internal/chat/`) implementing
   `registry.CompatCase` (`ID`, `Name`, `Desc`, `Run(ctx, model)`). The struct
   closes over the format's `*Client`.
2. Append it to the ordered case list returned by the format's `Format()`
   descriptor in the package's `cases.go` (the first entry is the basic test;
   when it fails, the runner skips the rest).
3. No CLI changes needed — `compatibility`, `list`, and the JSON report pick
   the new case up automatically.

## Adding a benchmark case

1. Implement `registry.BenchmarkCase` (`ID`, `Desc`, `Run(ctx, model, prompt)`)
   in the format package.
2. Wire it into `Format().Benchmark` in the package's `cases.go`.
3. `latency`/`throughput` run one case per format; add your format to the
   composition root (`formats` in `internal/cmd/compatibility.go`) if it is new.

## Adding an API surface

1. Create a package (e.g. `internal/messages/`) with a client, per-case files,
   a benchmark case, and a `Format()` descriptor — follow `internal/chat/`.
   `messages` shows the non-OpenAI pattern: `x-api-key` auth and its own HTTP
   client; `chat` and `responses` share `internal/openai`.
2. Register the descriptor in the `formats` slice in
   `internal/cmd/compatibility.go` (the composition root).
3. The CLI picks it up automatically: `--api-format <name>`, `list`, and
   `compatibility <name>:<case>` selection.
