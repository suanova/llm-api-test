---
name: llm-api-test
description: Run LLM provider API tests with this repo's llm-api-test CLI and generate comparison reports (markdown + static HTML page with charts). The CLI has seven runnable test types — compatibility (兼容性), quality sanity (质量小题), parameter semantics (参数语义观察), latency (延迟), throughput (吞吐), cache hit-rate (缓存), soak stability (稳定性/长稳) — combinable in any subset in one job. Use whenever the user asks to test LLM API compatibility, run basic output-quality sanity checks, benchmark latency/throughput (延迟/吞吐), measure prompt-cache hits (缓存), run soak/stability checks, compare multiple providers or endpoints (对比/哪个快/差距), or generate a test/benchmark report — even if they don't name the tool. Covers both OpenAI-style endpoints (chat/responses) and Anthropic-style endpoints (messages), including proxies (Astraflow, Cuberouter) and official APIs (DeepSeek).
---

# llm-api-test: provider compatibility & benchmark reports

Run the repo's CLI against one or more provider configs, then produce a
report the user can share. Two typical jobs:

1. **Single provider**: run one or more of the seven test types (below),
   output one report.
2. **Multi-provider comparison**: run the SAME test types on several configs,
   compare side by side, output a comparison report + chart page.

Work from the conversation, but if anything is unspecified, ask (AskUserQuestion
is fine) rather than guessing — especially test types, providers, and load.

## What you can run — present the full menu

The CLI runs exactly seven test types, one subcommand each. When the user
hasn't named the type(s), your reply must present this menu and ask which to
run — never silently narrow to one type, and never invent tests the CLI
can't run (it has no auth-failure, malformed-request, or error-mapping
probes; only the seven types below):

| Type | What it answers | API formats | Cost |
|---|---|---|---|
| `compatibility` | does the API implement the feature surface and protocol contract? (53 default cases: positive, multi-turn, truncation, multi-tool, thinking-tool closure, stream/usage, 21 negative incl. missing/orphan tool output; plus 208 opt-in probes — 44 sampling-boundary + 125 capability + 39 vision probes — judged against a reviewed baseline profile) | chat, responses, messages | cheap |
| `sanity` | basic output quality sanity: 18 deterministic short questions across arithmetic/logic/code/SQL/extraction/instruction following, exact/JSON graded (sanity-v1, not a benchmark) | chat, responses, messages | cheap |
| `semantics` | opt-in observation-only parameter semantics (semantics-v1): reasoning effort low vs high output/reasoning tokens, temperature 0 repeatability, high-temperature diversity, low top_p consistency | chat, responses, messages | cheap (~13 requests/format; 2 reasoning calls dominate) |
| `latency` | how fast is a short request (TTFB/TTFT/Total)? (`--scenario` adds three deterministic workloads with answer checks, an opt-in `reasoning` load scenario, or the long-running `gate` TTFT gate scenario) | chat, responses, messages | cheap (gate: long) |
| `throughput` | how fast does it generate (tokens/s, long prompt)? (`--scenario reasoning` is an opt-in reasoning-load preset) | chat, responses, messages | **expensive — opt-in** |
| `cache` | does prompt caching actually hit in a session (or the controlled groups cold/warm A/B design, or the opt-in TTL-expiry probe)? | chat, responses, messages | ~1-2 min (session); ~2-4 min (groups); ttl = waits + 3 probes |
| `soak` | is it stable over a long window (drops, stalls, idle resets)? | chat, responses, messages | **1h+ — never unprompted** |

Types **combine freely** in one job: run the chosen subset as separate
subcommands against the same config(s), each writing its own
`-o <type>-<desc>.json` (an existing `-o` file is refused unless `--force`),
then merge all JSONs into the single report. Exact commands per type below;
token/wall-clock figures in "Cost of a default run".

## Decision flow (clarify what's unstated)

1. **Test types** (pick from the menu above; any subset, combinable): when
   the user hasn't specified, present the menu and ask — don't default
   silently.
   - compatibility: default `--api-format all`. A provider's compatibility
     result is the whole point — run all formats unless told otherwise.
   - sanity: default `--api-format all`; cheap (18 short non-streamed
     questions per format, thinking disabled). Use it when asked for basic
     output-quality smoke/sanity or when the onboarding standard's quality
     sanity check is requested; it is not a capability benchmark.
   - semantics: opt-in observation-only; default `--api-format all`; records
     facts (no pass/fail gate, not part of the compatibility profile). Use
     when asked whether parameters actually have semantic effects (reasoning
     effort/sampling), not as an admission failure criterion.
   - benchmark: default `--api-format chat`. **Throughput is opt-in and
     expensive** — never run the `throughput` command unless the user asked
     for it. `latency` is cheap; offer it freely.
   - cache: all three formats; choose `--design session` (default, realistic
     agent session), `--design groups` (controlled cold/warm A/B; default 8
     groups × 4 phases per format = 32 streamed requests), or `--design ttl`
     (optional expiry probe; `--ttl-wait` required, verify the wait window is
     acceptable before running). soak: `chat`/`responses`/`messages` (default
     `chat` only).
2. **Providers**: discover `config.*.yaml` files in the repo root, show the
   user the list, and ask which to test. The user may also name configs
   directly. Config files hold real API keys — never print their contents.
3. **api-format ↔ config mapping**: OpenAI-style configs (base_url ending in
   `/v1`, e.g. `config.deepseek.yaml`) serve `chat` and `responses`;
   Anthropic-style configs (e.g. `config.deepseek.anthropic.yaml`, base_url
   `.../anthropic`) serve only `messages` (x-api-key auth). If the user asks
   to test a provider's `messages` surface, find the anthropic config — the
   openai-style one will not work for it, and vice versa.
4. **Benchmark load**: latency default is the CLI default (10 iterations × 5
   concurrency); `latency --scenario all` defaults to 20 × 1 serial per
   scenario per format (180 requests across 3 formats). Throughput default is
   **3 × 3** (`--iterations 3 --concurrency 3`)
   unless the user specifies; honor any explicit `--iterations/--concurrency`
   the user gives. Before running throughput, say what it costs: one
   deepseek-v4-flash request ≈ 1 min and ~6k tokens (3000-word article
   prompt), so 3×3 ≈ 3-5 min and ~50k+ tokens. Get a nod first if this
   wasn't already clear.

## Running the CLI

Get the binary once, then run it many times. From a checkout with Go:
`make build` (or `go build -o llm-api-test ./cmd/llm-api-test`). Without a
checkout, or without a Go toolchain, install a released binary instead — it
lands in `~/.local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/suanova/llm-api-test/main/install.sh | bash
```

`| bash -s -- v1.2.3` pins a version; on Windows, unpack the release `.zip`
instead (no installer script there yet). The commands below write
`./llm-api-test`; use whichever binary you installed.

### Contract review gate and guardrails

Every live command (`compatibility`, `profile`, `sanity`, `latency`,
`throughput`, `cache`, `soak`) requires `contract_reviewed: true` in its
config and exits 2 before sending any request when it is missing or false.
For an onboarding acceptance run:

1. Verify the provider's current API contract first (model IDs, endpoints,
   fields, defaults, limits) and fill `contract_review_note` with sources,
   date and key changes; only then set `contract_reviewed: true`. Never flip
   it on the user's behalf without the review.
2. Set the `limits` block to the authorized test budget/guardrails
   (`max_requests`, `timeout_seconds`, `max_output_tokens`, `max_input_bytes`,
   `max_estimated_cost`, `input_cost_per_million`, `output_cost_per_million`).
   Limits are enforced at the HTTP client layer for every request; once a
   limit is hit, further requests are refused locally with a `guard:` error
   while collected evidence is retained. Report the refusal; do not raise the
   limit without the user's approval.
3. Never overwrite prior outputs: `-o` refuses an existing file unless
   `--force`; for retests use a new work directory/new `-o` paths and a new
   `report --out-dir` (never reuse old evidence).

### Cost of a default run

Quote these before running anything on a metered proxy. Rough figures
(English ≈ 4 chars/token); README "What each test measures & costs" has the
full table and caveats.

| Command | Default load | Est. tokens | Wall clock |
|---|---|---|---|
| `sanity` | 18 short questions × 3 formats (54 non-streamed requests) | ~1-2k tokens per format | seconds |
| `semantics` | 13 requests × 3 formats (2 reasoning calls at 4096 cap + 11 short sampling calls per format) | ~1-2k tokens per format | seconds |
| `latency` | 10×5 = 50 short req (or `--scenario all`: 3 × 20 serial per format; `--scenario reasoning` 20×1) | ~1k total default; scenario suite ~30k input + ~7k output per format; reasoning scenario higher | seconds (scenario suite: ~1-3 min; reasoning longer per sample) |
| `throughput` | 3×3 = 9 long req | ~40-60k **output** | ~3-5 min |
| `cache` | 8-turn session (or `--design groups`: 8 groups × 4 phases per format; or `--design ttl`: 3 probes) | ~50k input, mostly cache-hit on warm turns; groups ~48k input + ~5k output per format; ttl tiny | ~1-2 min (session); ~2-4 min (groups); ttl = `--cache-wait` + `--ttl-wait` + 3 probes |
| `soak` | 1h: ~120 short + 12 long turns | ~10-15k total | 1h (the run time is the cost) |

So the expensive things are `throughput` (≈ same output tokens as an hour of
`soak`) and the hour `soak` ties up — never run either unprompted. Note some
providers (DeepSeek v4) ignore generation caps: `throughput` output can
exceed 4096 tokens/request and take minutes.

### Compatibility

```bash
./llm-api-test compatibility -c <config>                 # all formats
./llm-api-test compatibility -c <config> --api-format chat
./llm-api-test compatibility -c <config> responses:instructions   # one case
./llm-api-test compatibility -c <config> seed            # every case named seed
./llm-api-test compatibility -c <config> --profile profiles/model.yaml  # probes vs reviewed baseline profile
./llm-api-test profile -c <baseline-config> -o profiles/model.yaml     # generate a baseline profile snapshot
./llm-api-test list                                       # available cases (53 default + 208 probes)
```

Requests stream by default; `--no-stream` disables. `-o report.json` writes
the JSON report (text still goes to stdout). Each case result carries
`intent` (`positive` / `negative` / `probe`), `verdict` (`PASS` / `FAIL` /
`INCONCLUSIVE` / `NOT_RUN`), `support`, and an `evidence` array with each
exchange's request, HTTP status, finish/terminal marker, raw usage and
`usage_issues`, error object, timing and raw response. Exit code is 0 only
when every case is `PASS`; a non-`PASS` basic case gates the format's rest to
`NOT_RUN` (`skipped: basic failed`) — gating applies only when the first
selected case is `basic`. Negative cases pass when the endpoint rejects the
request with a 4xx and an error object.

**Probe matrix and baseline profile.** The 208 probes (`<format>:probe-*`,
intent `probe`; chat 72 / responses 81 / messages 55) are opt-in: a default
compatibility run is still the 53 cases; probes run with `--profile` or an
explicit probe selector. Without a profile they are observation-only
(`INCONCLUSIVE`, detail `observed ...`). Probes cover 44 sampling boundaries
(`temperature` including messages 2 / 2.1, `top_p` including 0.5, single
`stop`/`stop_sequences` values, `stream`/`stream_options` validation,
`logprobs`, output budgets including chat `max_tokens` 393216/393217),
125 capability parameters (thinking/reasoning effort levels and mapping
values `minimal`/`medium`/`xhigh`/`ultra`, default thinking, thinking with a
small output budget, reasoning/thinking history passback with/without tools
across all three formats, completed tool history continuation, JSON output
escaping, `tool_choice` modes, thinking+forced
tool, tool name/schema boundaries, `strict`, multi-tool, custom/builtin
tools, `response_format`/`text.format`/verbosity/top_logprobs, responses
protocol-compat fields, messages `container`/`mcp_servers`/`service_tier`/
`top_k`/metadata, chat penalties, `user_id`/`user` bounds), and 39 vision
probes (inline base64 PNG/JPEG/GIF/WebP
fixtures, `detail` low/high/auto/invalid, MIME mismatch, chat `file_data`,
responses `developer` role, two images, corrupt data, system/assistant role
negatives, responses missing/two sources). Some probes record facts on 2xx
responses (`reasoning_present`, `tool_call_present`, `logprobs_present`,
`image_answer_ok` for red-square count 3 / 6).

To compare a supplier against a baseline:

1. Generate the profile from the baseline config (exactly one model):
   `llm-api-test profile -c baseline.yaml -o profiles/<model>.yaml`
   (`-o` required; non-streamed per-format `basic` preflight must pass; aborts
   without writing if any probe is inconclusive/unexpected; refuses to
   overwrite unless `--force` is passed). When a provider has separate
   OpenAI-style and Anthropic-style configs, generate per `--api-format` and
   merge the `probes` maps into one `profiles/<model>.yaml`.
2. Review the snapshot and set `reviewed: <date>` in the YAML — an unreviewed
   profile is refused (exit 2).
3. Run `compatibility -c supplier.yaml --profile profiles/<model>.yaml`:
   `PASS` when a probe's accept/reject outcome and recorded facts match the
   profile, `FAIL` on mismatch, `NOT_RUN` (`probe not in profile`) when the
   profile has no entry. If `profile.model` differs from the configured model
   (supplier deployment names often differ, e.g. `deepseek-v4-flash`), the text
   report prints a warning and continues. The `-o` JSON adds `profile` metadata
   and probe evidence (`facts`) for skill-side baseline diffs.

### Quality sanity

```bash
./llm-api-test sanity -c <config>                    # all three formats
./llm-api-test sanity -c <config> --api-format chat  # one format
./llm-api-test sanity -c <config> -o sanity.json     # JSON with per-question evidence
```

- Runs the frozen `sanity-v1` set: 18 deterministic short questions, three
  each across arithmetic, logic, code, SQL, extraction, and instruction
  following (IDs `sanity:<domain>-NN`). It is a basic output-quality smoke
  check, not a capability benchmark or leaderboard.
- Each request is non-streamed (even without `--no-stream`), thinking is
  disabled (`reasoning_effort` none / `reasoning.effort` none / messages
  `thinking: disabled`), and the output cap is 2048 tokens. All 18 must pass:
  scalar answers are trimmed and compared exactly; JSON answers are parsed and
  compared structurally. Any failure exits 1 and prints `expected …, got …`.
- Text output prints one line per question plus per-domain counts and
  `sanity: N/18 PASS`; `-o` writes `[]SanityJSONReport` including prompt,
  expected, grade, verdict, actual, detail and the exchange evidence.

### Parameter semantics

```bash
./llm-api-test semantics -c <config>                    # all three formats
./llm-api-test semantics -c <config> --api-format chat  # one format
./llm-api-test semantics -c <config> -o semantics.json  # JSON with per-call evidence + facts
```

- Opt-in, **observation-only** `semantics-v1` suite: 13 non-streamed requests
  per format/model. Reasoning effort low vs high on a pinned multi-part
  arithmetic prompt (`5268`; facts answer_ok, output/reasoning tokens,
  high_effort more/same/less); temperature 0 ×3 consistency; temperature 1 ×4
  diversity; temperature 1 + `top_p: 0.01` ×4 collapse. Sampling requests
  disable thinking and use a 32-token cap.
- Facts are for observation only — never a pass/fail admission gate and not
  part of the compatibility profile matrix. Exit 1 only when a request fails
  (transport/non-2xx); semantic facts never fail the run (failed group facts
  show `n/a`).
- `-o` writes `[]SemanticsJSONReport` (`suite: "semantics-v1"`, `calls[]`
  with per-request evidence, `facts`, `failed`). The acceptance `report`
  command accepts it as an observation-only section (no diff rows).

### Benchmark

```bash
./llm-api-test latency -c <config> --api-format chat --iterations 10 --concurrency 5
./llm-api-test latency -c <config> --scenario all --api-format all --reasoning-effort none --fresh-connection
./llm-api-test throughput -c <config> --api-format chat --iterations 3 --concurrency 3
# long-context tier run: ~N-token filler prompt, output capped (e.g. 100:1 ratio)
./llm-api-test throughput -c <config> --input-tokens 8000 --max-output-tokens 80
```

- The prompt is fixed per command (`latency`: pong; `throughput`: a fixed
  "write a ~3000-word article" prompt, ~4-6k output tokens) unless `--scenario`
  (latency and throughput) selects the deterministic suite — `short`
  (arithmetic), `long-input` (180-line prefix + arithmetic), `long-output`
  (JSON array 1..100), or `all` — or `--input-tokens N` replaces it with a
  deterministic filler prompt of about N tokens (the provider's `usage`
  reports the real size; the report labels the run `filler:<N>`). There is no
  free-form `--prompt` flag.
- The opt-in `reasoning` scenario (`--scenario reasoning`, not included in
  `all`) is a multi-part arithmetic workload with a pinned answer check that
  invites extended reasoning; use it for reasoning-load latency/throughput
  and pair with `--reasoning-effort high` where supported. It costs much more
  per sample than the three standard scenarios.
- `--scenario` runs default to 20 iterations × 1 concurrency (serial) per
  scenario per format for latency and 3 × 1 for throughput; explicit
  `--iterations`/`--concurrency` win. It cannot be combined with
  `--input-tokens`, `--prompt-salt`, or rate mode. Each request gets a
  distinct task variant and an answer check: the report shows
  `Assertion: passed/checked`; any assertion failure exits 1.
- `--scenario gate` runs the supplier-onboarding TTFT gate scenario (appendix
  A.5.1/A.5.2) instead of the three observation scenarios: six input-length
  tiers (`lt6k`, `6-16k`, `16-32k`, `32-64k`, `64-128k`, `128-256k`), thinking
  off, 1000-token output cap, shared cached prefix + unique tail, warmup +
  steady open-loop phases at per-tier RPM/in-flight from the standard.
  `--tier all|<name,...>` selects tiers, `--declared-context`, `--declared-tpm`,
  `--declared-rpm`, `--declared-concurrency` apply supplier limits, `--p99`
  runs to 300 valid samples for P99 judgment, and
  `--messages-total-input unconfirmed|exclusive|inclusive` sets the messages
  coverage contract. Per tier it reports PASS/FAIL/INCONCLUSIVE/N/A against
  the A.5.1 standard minimums; it is a long run (>=5 min steady per tier at
  the default rates) and not cheap — only run it when the user asks for the
  gate. `-o` writes a `GateJSONReport` array.
- `--fresh-connection` opens a new connection per request (keep-alive reuse
  and HTTP/2 multiplexing disabled) so client-side timing includes TCP/TLS
  setup, matching the per-request connection methodology; recorded as
  `fresh_connection: true`. Default benchmark runs reuse keep-alive
  connections (cheaper TTFB than a fresh-connection measurement).
- `--prompt-salt` (with `--input-tokens`) prepends a fresh random nonce to
  every request's filler prompt, so nothing hits the provider's prefix cache
  — the mode for uncached-traffic runs (throttle/capacity probes, cache-claim
  verification). The run is labeled `filler+salt:<N>`; a salted run shows no
  `Cache:` line, which is the acceptance check.
- `--max-output-tokens M` overrides the 4096 generation cap. Pair it with
  `--input-tokens` to reproduce a vendor benchmark's fixed input:output
  ratio (e.g. 100:1) at a given context tier.
- `--reasoning-effort E` passes the value through to chat (`reasoning_effort`)
  and responses (`reasoning.effort`); for messages, `none` sends
  `thinking: {"type": "disabled"}` (other values ignored). Reasoning models
  count reasoning tokens in `completion_tokens`, so a small cap (e.g. the
  100:1 ratio) gets eaten by thinking and the visible answer never starts —
  use `none` to disable thinking on providers that support it (fncompute
  kimi-k3 does).
- **Rate mode** `--rps N --duration T` (with `--max-in-flight M`) runs a
  sustained open-loop load instead of waves — the mode for verifying a
  vendor's RPM/TPM capacity commitment: offered vs achieved rate,
  sent/shed/completed, HTTP 429/5xx tallies, in-flight distribution.
  E.g. `latency --rps 20 --duration 3m --input-tokens 1000 --max-output-tokens 10 --reasoning-effort none`.
- Reports carry p50/p90/p95/p99 (nearest-rank); JSON includes a per-request
  `requests[]` array (tpot_ms/otps/tokens/cached_tokens/reasoning_tokens,
  `started_at`, `answer_ok`) plus `valid`, `slow`, `assertion`, `scenario`,
  `fresh_connection`, and report `started_at`/`finished_at` so statistics can
  be recomputed from raw data.
- Always pass `-o <path>.json` so you can build comparison tables and the
  chart page from structured data instead of parsing the text report.
- A live progress line goes to **stderr** (`[benchmark] elapsed 5s, 3/10
  requests completed`); the report prints to stdout. Capture both: redirect
  stdout to the raw text report, let stderr show progress (or 2>/dev/null
  when running in the background).
- Benchmark requests cap generation at 4096 tokens, but some providers
  (e.g. DeepSeek v4) ignore the cap field — the benchmark context timeout
  (120s per wave request across all formats × models × scenarios, min 10 min)
  is the real backstop. A run that looks hung is usually just a long
  generation: check the stderr progress line before concluding anything.

### Cache hit rate

```bash
./llm-api-test cache -c <config> --api-format chat|responses|messages|all --turns 8
./llm-api-test cache -c <config> --design groups --api-format all --groups 8 --cache-wait 3s --reasoning-effort none
./llm-api-test cache -c <config> --design ttl --ttl-wait 5m --api-format all --reasoning-effort none
./llm-api-test cache -c <config> --api-format messages --messages-total-input exclusive
```

- **Session design** (default, `--design session`): a stable prefix (system
  prompt + tool definitions) with a history growing one turn at a time —
  mirrors how Claude Code (explicit `cache_control` breakpoints) and Codex
  (automatic prefix cache) actually use caching. Non-streamed. `chat` and
  `responses` use automatic prefix cache; `messages` uses three
  `cache_control: ephemeral` breakpoints (system, last tool, last history
  message).
- **Groups design** (`--design groups`): `--groups` independent groups
  (default 8) × 4 phases (`prewarm`, `warm1`, `cold`, `warm2`), serial,
  streamed; unique random warm/cold prefixes (140-line inventory prefix +
  `Return exactly CACHE_OK.`), even/odd phase order swap, `--cache-wait`
  (default 3s) after prewarm, `CACHE_OK` assertion. Reports per-phase
  observed/missing, hit requests, request hit rate, token coverage, timing,
  paired warm-vs-cold TTFT median, cold-pollution count, and a verdict.
- **TTL design** (`--design ttl`): prewarm one fresh prefix, wait
  `--cache-wait` (default 3s), confirm a warm hit, wait `--ttl-wait`
  (required, >0; context-aware), resend the identical prompt and check for a
  miss. Verdicts: `cache expired` (warm hit confirmed and after-wait
  `cached=0`), `cache retained` (still cached), or `inconclusive` (warm miss,
  missing hit field, probe error, cancellation). Exit 0 only for
  `cache expired`; retained/inconclusive exits 1. `-o` writes
  `CacheTTLJSONReport` (`design: "ttl"`, `ttl_wait_ms`, probes, verdict,
  reasons).
- **Missing fields are not zero**: field presence comes from raw usage JSON
  (value 0 = observed, absent key = missing). A session whose warm turns
  never report a hit field is `inconclusive`, not `no cache observed`.
- **Total-input contract**: chat/responses are `inclusive`. `messages`
  defaults to `unconfirmed` (`--messages-total-input`): token coverage /
  token-weighted rates are omitted (`n/a`) until you confirm the endpoint's
  semantics with `exclusive` (input + cache_read + cache_creation) or
  `inclusive` (input).
- `--reasoning-effort none` disables thinking on all three formats (messages
  maps `none` → `thinking: {"type":"disabled"}`); pass it for cache runs to
  mirror the reference package's thinking-disabled measurement (and to keep
  reasoning from consuming the 300-token answer cap).
- `--no-stream` is rejected for all designs (session always non-streamed,
  groups and ttl always streamed); `--turns` is session-only, `--groups` is
  groups-only, `--ttl-wait` is ttl-only, `--cache-wait` applies to groups and
  ttl.
- A live progress line goes to **stderr** (`[cache] elapsed 5s, 3/8 turns
  completed`, `.../32 probes completed` for groups, or `[cache-ttl] ttl wait:
  ...` for ttl); the report prints to stdout. Same for `compatibility`
  (`[compat] ... cases completed`) — a silent stderr means the run is
  genuinely stuck, not just slow.

### Soak (long-duration stability)

```bash
./llm-api-test soak -c <config> --duration 1h --interval 30s   # chat + responses + messages
./llm-api-test soak -c <config> --duration 10m --interval 15s  # quick probe run
./llm-api-test soak --idle-gaps ""                              # no idle probes
```

- Long-window gateway/proxy stability: one short streamed request per turn
  (with idle-probe windows and a longer generation every `--long-every`
  turns) and per-turn failure classification. Wall-clock heavy — a 1h soak is
  ~120 turns of mostly waiting; token cost is trivial.
- Failure classes: `conn`, `timeout`, `stall` (no data for `--stall`),
  `dropped` (stream ended before its completion marker — chat: `[DONE]`/
  `finish_reason`, responses: `response.completed`/`response.incomplete`,
  messages: `message_stop`), `http-429`/`http-5xx`/`http-4xx`, `other`.
  Failed turns do not abort the session.
- Default `--idle-gaps 1m,5m,10m` pause traffic mid-run to expose proxies
  that kill idle keep-alive connections; the first turn after each gap is
  the probe result. net/http usually heals stale-connection reuse silently at
  the protocol level; the `conn:` line (httptrace) now makes this visible:
  `reused X/N turns, new Y, retried Z`, and idle-probe/failure lines carry
  `conn reused idle 10m` / `conn new` / `conn retried (2 attempts ...)`. A
  retried probe means the proxy dropped the idle connection but net/http
  recovered on a fresh one; a *visible* failure means it did not recover.
- Text report: class tallies, connection summary, failure timeline, probe
  results, per-bucket latency. Any failed turn → exit 1. `-o report.json`
  adds aggregate `conn_turns`/`conn_reused`/`conn_new`/`conn_retried` plus
  per-probe/failure `conn` details (`attempts`, `reused`, `new`, `was_idle`,
  `idle_ms`, `retried`). Benchmark reports carry the same observations: a
  `Conn:` line and per-request `conn` in `requests[]`.

### Reading results

- Verdict lines (`PASS`/`FAIL`/`INCONCLUSIVE`/`NOT_RUN`): read the detail
  text — `FAIL` on a 2xx/3xx response is an incompatibility (e.g. unsupported
  param, unexpected response shape), not necessarily an outage. `INCONCLUSIVE`
  means no capability verdict (no HTTP response, or a read error/timeout
  before completion); `NOT_RUN` means gated behind a failed `basic` case.
  Negative cases (`auth-*`, `missing-*`, `invalid-param`, `*-tool-output`) pass when the
  endpoint rejects with a 4xx and an error object.
- The `-o` JSON `evidence` array is the raw material for baseline diffs:
  compare `http_status`, `error`, `finish`, `terminal`, `usage`/`usage_issues`
  and `timing_ms` per case across two runs.
- Compatibility exact-match cases (`chat:system-message`,
  `responses:instructions`, `messages:system`, the follow-up turn in
  `*:multiturn`, the `name` field in
  `response_format`/`text.format`) assert exact model output and can flake
  even at temperature 0 on reasoning models. If one fails while its siblings
  pass, re-run that case once before reporting it as a failure.
- Benchmark JSON: per-request p50/p95/p99/min/max for TTFB/TTFT/Total,
  TPOT/TPS/Tokens in throughput mode, RPS, Failed, ElapsedMS; plus `valid`
  (observed/total timing counts), `slow` (TTFT >5s/>10s/>20s counts; denominators
  valid TTFT and `total_requests`), `assertion` (checked/passed), `scenario`,
  `fresh_connection`, report `started_at`/`finished_at`, and per-request
  `started_at` and `answer_ok`.
- TTFT is the first answer-text delta on all three formats (reasoning/thinking
  excluded); TTFB is the first response body byte. Failed requests keep any
  timing they already observed and remain in the timing denominators (`Valid:`
  shows observed/total; missing observations are not silently dropped). A
  wrong scenario answer fails the command (exit 1) even though the HTTP
  request succeeded. Percentiles are nearest-rank; the reference package uses
  linear interpolation and per-request fresh connections
  (`--fresh-connection` here; default runs reuse keep-alive connections).

## Reports

Two deliverable formats, both produced for every job:

### 1. Markdown report (always)

Save to `reports/` with a dated filename (`reports/benchmark-YYMMDD-<desc>.md`,
or `reports/compat-YYMMDD-<desc>.md`). Follow the house style in
`reports/benchmark.md` and `benchmark-report-260731.md`:

```markdown
# <Provider A> vs <Provider B> — <API surface>

Date: YYYY-MM-DD
- API surface: ... (`POST /responses`)
- Prompt: pong (latency) / long thorough prompt (throughput)
- Load: N iterations × N concurrency = N requests per endpoint
- Model: <model> (same model across endpoints for apples-to-apples)

## Results
| Endpoint | p50 Total | p95 Total | p99 Total | min | max | TTFB p50 | Streaming | Failures |
|---|---|---|---|---|---|---|---|---|
Elapsed: ...

## Speed gap
- vs baseline: ×N.2 slower at p50
- pairwise: p50 differs by Xms (Y%)
- streaming quality: TTFB vs TTFT (true streaming vs buffered)

## Stability
- per-endpoint: X/Y OK; describe any FAILED (error vs parsing incompatibility)

## Summary
- bullets: what won, what's stable, what's a real problem vs a client interop gap

### Recommendation
- concrete: which endpoint to use when, and why
```

For single-provider runs, keep the same sections minus the comparison ones
(Results + a short analysis of what passed/failed and why).

### 2. Static HTML page (always)

Save to `reports/` alongside the markdown report, e.g.
`reports/compat-YYMMDD-<desc>.html`. Both page types are self-contained — no
external CSS, JS, fonts or images — because they are opened directly from
`file://` or a static server.

**Start every page with `<meta charset="utf-8">` (right before `<title>`).**
Opened from disk a page has no declared encoding, and non-ASCII text (e.g.
Chinese reports) silently renders as mojibake.

#### 2a. Compatibility reports — build from the template

Copy `.claude/skills/llm-api-test/assets/compat-template.html` to
`reports/compat-YYMMDD-<desc>.html` and fill it in. Do not hand-write a
compatibility page, and do not restyle it: the template's tokens and components
are shared by every compatibility report, so changing them there changes every
report at once.

The page carries a single `REPORT` object and renders the tiles, ranked bars,
matrix and legends from it; the schema is documented above `const REPORT`. The
contract:

- **Matrix** — rows are models, columns are cases grouped under a band per API
  surface, one cell per (model, case). The same shape covers a 1-model
  `--api-format chat` run (1 × 5) and a 20-model sweep; only the width changes.
- **Cell states** — `P` pass · `F` incompatibility · `U` did not complete /
  inconclusive (timeout/transport or probe — *not* a capability verdict) · `N`
  not run (gated behind a failed `basic` case). Case names come from
  `./llm-api-test list` and the run's `-o` JSON.
- **Counts are derived, never typed.** A tile that corresponds to a cell count
  takes its number from the data (`from:`), so it cannot contradict the matrix.
  Only a figure that is genuinely not one count (e.g. a "333/340" that folds in
  re-runs) is given literally, with the arithmetic explained in its detail line.
- **Every `U` cell must say what backs it.** A timeout is not a pass. If the
  cell was re-run, its tooltip names the re-run and its result; if it was not,
  the tooltip says so. Never write "passes on re-run" without the saved JSON.
- Free-form prose goes in the two marked sections — "What the sweep found" and
  "Recommendation". Everything above them is rendered.

#### 2b. Benchmark reports — charts

Save as `reports/benchmark-YYMMDD-<desc>.html`, showing:
- bar charts comparing p50 (and p95/p99) Total per endpoint/model — inline
  SVG, no external libraries
- the results table, stability notes, and the recommendation

Before writing the page, load the `artifact-design` skill to calibrate the
design effort.

### 3. Standard acceptance package

For supplier admission, combine the selected `-o` JSON reports into a
deterministic package with the `report` subcommand (no network requests; it
refuses an existing `--out-dir`, so use a new work directory per run/retest):

```bash
./llm-api-test report --out-dir acceptance/<run> \
  --supplier "<supplier>" --channel "<channel>" \
  --baseline <baseline-compat.json> \
  compat.json sanity.json gate.json cache.json
```

- Inputs can be any mix of compatibility/sanity/semantics/benchmark/cache
  (session/groups/ttl)/gate/soak reports; the type is auto-detected.
  `semantics` is observation-only (no diff rows); cache TTL verdicts other
  than `cache expired` become P1 rows (`cache:ttl:<format>:<model>`). Pass
  baseline report files with `--baseline` so E-4 rows carry baseline results
  and `基线共有`.
- The command writes `scorecard.json`, `report.md`, `decision-record.md`,
  `diffs.csv`, `evidence/{layers,requests,diffs,manifest.json}` and
  `evidence.zip` + `evidence.zip.sha256` with sanitized inputs, per-case
  evidence and SHA256 hashes. Packaging refuses any file that still matches a
  credential-like pattern. Never hand-edit the JSON/CSV/evidence files;
  `report.md` and `decision-record.md` are drafts to review and extend.
- Review the drafts against the standard: fill the E-1/E-2/E-3 declarations,
  frozen config and actual test time window (do not use package time as test
  time), commitment verification, billing reconciliation, exceptions/waivers
  and final signature/decision. Keep `INCONCLUSIVE`/`NOT_RUN`/`NO_BASELINE`
  explicit and state that the decision is preliminary or incomplete where
  declarations, billing (#2) or multimodal (#1) data is missing. Do not turn
  `INCONCLUSIVE`/`NOT_RUN` into pass. Before delivery, verify the package
  checksum (`sha256sum -c evidence.zip.sha256` inside the out-dir, or compare
  `evidence.zip` against the sidecar).

## Pitfalls (learned the hard way)

- **DeepSeek ignores `max_completion_tokens`** — benchmark caps are
  best-effort; the timeout and progress line are the real bounds.
- **`semantics` is observation-only** — facts like `temp0_consistent=false` or
  `high_effort_reasoning=less` are observations, not failures; do not turn
  them into admission gate results. Use `cache --design ttl` only with an
  agreed `--ttl-wait` (it blocks for that duration).
- **`json_schema` response_format is not universally supported** —
  DeepSeek only accepts `json_object`; the tool's chat `response_format` and
  responses `text.format` cases differ deliberately.
- **messages needs the anthropic config** — running `messages` against an
  OpenAI-style config fails auth/endpoint.
- **Streamed vs plain responses differ in shape** — a parser bug in the tool
  (not the provider) can surface only against a real API. If a case fails
  with a weird detail (e.g. empty function name), check `-v` raw output and
  the tool's stream parser before blaming the provider.
- **A FAIL with `HTTP 4xx` from a "supported" feature** usually means the
  provider doesn't implement that feature — quote the error in the report.
- **HTML pages need an explicit `<meta charset="utf-8">`** — files opened
  directly otherwise get no charset, and non-ASCII (e.g. Chinese) text
  silently renders as mojibake. Only caught at browser-verification time, so
  declare it from the start.
- **"Passed on re-run" is a claim that needs the re-run's JSON on disk** —
  without the artifact the classification is unfalsifiable, and a report will
  eventually assert a re-run that never happened (one did). Save every re-run
  with `-o` and let the artifact decide the cell. A timeout is `U` (did not
  complete), never `F`: the request never produced a capability answer.
