# Vision probe matrix design

Date: 2026-12-18
Status: draft for review

## Context and intent

The compatibility probe matrix (124 probes) now covers sampling boundaries and
capability parameters, but **vision/image understanding is the last uncovered
capability domain** (`baselines/deepseek-flash/official-contract.md` §7 and §9).
DeepSeek official `deepseek-flash` supports image understanding while
`deepseek-v4-pro` does not; a supplier of a vision-capable model must be
compared against an official baseline on image inputs too.

The reference package covers this domain with ~43 enabled vision/image cases
across the three protocols using one synthetic inline image (4-character code +
3 red squares): positive cases (formats/detail/MIME/roles/two images), negative
cases (corrupt, wrong roles, missing/duplicate sources) and semantic assertions
(expected code + square count). Our existing probe mechanism sends raw JSON
(`SendRaw`), records accepted/rejected outcomes plus deterministic facts, and
stores a reviewed per-model profile — vision probes fit it directly.

Approach agreed with the user: extend the probe matrix (add probes to each
format's `probeCases`, no new command), keep the snapshot layer
(accepted/rejected) and add one deterministic semantic fact
`image_answer_ok` on positive image probes.

## Goals

- Add inline-image vision probes for all three formats, covering:
  - inline base64 image formats: PNG, JPEG, GIF, WebP;
  - `detail` values low / high / auto (chat, responses) plus invalid detail
    outcome; original is covered by the base format probes;
  - MIME mismatch (PNG bytes declared as `image/jpeg`; docs say content is
    detected by actual bytes);
  - chat `file` block with `file_data`; responses `developer` role image;
  - two images (expected total red squares = 6);
  - negative/outcome-only cases: corrupt image data, image in `system` /
    `assistant` roles (all formats), responses missing source / two sources;
- Record `image_answer_ok` ("true"/"false") on 2xx responses of positive image
  probes, derived from a deterministic synthetic image + prompt, alongside the
  existing `reasoning_present` / `tool_call_present` facts;
- Keep the profile schema (`version: 1`), CLI flags and supplier comparison
  flow unchanged; regenerate the DeepSeek official baseline profile/evidence
  and update docs.

## Non-goals

- External image URL downloads (network/flaky; docs allow http(s) URLs) and
  Files API `file_id` upload flows.
- Image size/dimension/count limits (32 MiB / 8192 px / 600 images etc.) —
  impractical for a probe suite.
- `vision_no_image` control case from the reference package.
- Semantic quality grading beyond the deterministic red-square count (no OCR
  quality, no multi-image reasoning beyond the 2-image total).
- Messages `document` content blocks and other non-image media.
- Streaming image probes (probes stay non-streamed via `SendRaw`).

## Approaches considered

- **A (chosen): extend existing per-format probe lists with a shared vision
  fixture and `image_answer_ok` fact.** Reuses `probeCase`, `profile` v1 and
  `JudgeProbe`; supplier comparison needs no new surface. Fixture is shared in
  `internal/cases` so all formats and tests use identical bytes.
- **B (rejected): vision as default compatibility functional cases
  (positive/negative with PASS/FAIL).** Closer to the reference package's
  functional cases, but hardcodes model-specific expectations into default
  cases and forks from the baseline-profile comparison model; would also grow
  the default 35-case run.
- **C (rejected): a separate `vision` command/design.** New CLI surface and
  separate reporting for one capability domain; unnecessary when probes already
  have profile/baseline support.

Fixture generation approach: **pre-generate tiny PNG/JPEG/GIF/WebP images once
and embed base64 constants** (chosen) rather than drawing at runtime with Go
stdlib: Go stdlib can encode PNG/JPEG/GIF but not WebP; embedding keeps all
formats byte-identical across formats/tests and avoids runtime drawing code.

## Decisions

### Image fixture

- Canvas: 240×120 white RGB with three 32×32 red squares at x = 24 / 104 / 184,
  y = 44..75 (`fill = (220, 20, 20)`).
- Generated once with Python PIL (12.3.0 available locally) into PNG, JPEG, GIF,
  WebP; observed sizes ≈ PNG 436 B, JPEG 1937 B, GIF 546 B, WebP 306 B.
- Base64 constants embedded in `internal/cases` (`vision_fixtures.go`), data URL
  helper builds `data:image/<type>;base64,<b64>`.
- MIME-mismatch helper: PNG base64 bytes with declared media type `image/jpeg`.
- Corrupt helper: `data:image/png;base64,not-valid-base64!!!` (verified returns
  400 on official chat).
- Prompts:
  - single: `Count the red squares in the image. Return only JSON: {"red_squares": <count>}`
    → expected 3.
  - two images: `There are two images. Count the red squares across both images. Return only JSON: {"red_squares": <total>}`
    → expected 6.
- Spike against official DeepSeek (chat, reasoning_effort none, max_tokens 128):
  single PNG returned `{"red_squares": 3}` (227 input / 8 output tokens);
  two images returned `{"red_squares": 6}`; invalid detail returned 422;
  corrupt data returned 400; chat system-role image returned 200 accepted
  (probe will record baseline outcome).

### Facts and parsing

- `image_answer_ok` is computed only on 2xx responses (rejected responses carry
  no facts), values are `"true"` / `"false"`.
- `cases.VisionAnswerOK(content string, want int) bool`:
  1. trim whitespace; try JSON decode into `{"red_squares": number}`; if the
     object has `red_squares == want` → true;
  2. fallback: extract the substring from the first `{` to the last `}` and
     retry JSON decode (tolerates surrounding prose/fences);
  3. fallback: trimmed content equals `strconv.Itoa(want)` (bare number) → true;
  4. otherwise false.
- Per-format fact helpers wrap `VisionAnswerOK` with the 2xx guard and
  `res.Content`:
  - `chatImageAnswerOK(want int) func(*Result) map[string]string`
  - `responsesImageAnswerOK(want int) func(*Result) map[string]string`
  - `messagesImageAnswerOK(want int) func(*Result) map[string]string`
- Facts apply to positive probes only (format, detail valid, MIME mismatch,
  chat file_data, responses developer role, two images). Invalid detail,
  corrupt, role negatives, responses missing/two sources record outcome only.

### Request shaping

- Vision probes use the format's capability base with 256-token caps and
  thinking-off control: chat `reasoning_effort: "none"`, responses
  `reasoning: {"effort":"none"}`, messages `thinking: {"type":"disabled"}`.
- chat image block:
  `{"type":"image_url","image_url":{"url":"data:image/png;base64,...","detail":"original"}}`
  inside `messages[0].content` blocks next to a text block; `file` block for
  `probe-image-file-data`:
  `{"type":"file","file_data":"data:image/png;base64,...","filename":"probe.png"}`.
- responses input: `[{"role":"user","content":[{"type":"input_text","text":prompt},{"type":"input_image","image_url":"data:...","detail":"original"}]}]`;
  `image-developer-role` uses role `developer`; `image-missing-source` sends
  `{"type":"input_image"}`; `image-two-sources` sends both `image_url` and
  `"file_id":"file-api-probe"`.
- messages content blocks:
  `[{"type":"text","text":prompt},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"<raw-base64>"}}]`;
  MIME mismatch uses `media_type: "image/jpeg"` with PNG data.
- Negative role probes place the image block in a `system` or `assistant`
  message for that format (chat/responses/messages), with a minimal user text
  turn so the probe isolates the role-image rule from conversation-shape
  validity:
  - chat role-system: `[{"role":"system","content":[text single prompt, image block]},{"role":"user","content":"Reply with OK."}]`;
    chat role-assistant: `[{"role":"user","content":"Reply with OK."},{"role":"assistant","content":[text single prompt, image block]}]`.
  - responses role-system: `[{"role":"system","content":[input_text single prompt, input_image]},{"role":"user","content":[input_text "Reply with OK."]}]`;
    responses role-assistant: `[{"role":"user","content":[input_text "Reply with OK."]},{"role":"assistant","content":[input_text single prompt, input_image]}]`.
  - messages role-system: message-level role `system` (`{"role":"system","content":[text single prompt, image block]}`)
    followed by `{"role":"user","content":"Reply with OK."}` — this matches
    the reference package and chat/responses naming, not the top-level
    `system` field; messages role-assistant: `{"role":"user","content":"Reply with OK."}`
    followed by `{"role":"assistant","content":[text single prompt, image block]}`.
  - These are outcome-only probes: the profile records whatever the official
    endpoint returns (accepted or rejected); no expected outcome is asserted.

## Probe inventory

New totals: chat 14, responses 16, messages 9 = **39 new probes**; matrix grows
from 124 to **163** (chat 56 / responses 68 / messages 39).

### Chat (14 new)

| Probe | Request | Facts |
|---|---|---|
| `chat:probe-image-png` | PNG data URL, detail original | image_answer_ok (3) |
| `chat:probe-image-jpeg` | JPEG data URL, detail original | image_answer_ok (3) |
| `chat:probe-image-gif` | GIF data URL, detail original | image_answer_ok (3) |
| `chat:probe-image-webp` | WebP data URL, detail original | image_answer_ok (3) |
| `chat:probe-image-detail-low` | PNG, detail `low` | image_answer_ok (3) |
| `chat:probe-image-detail-high` | PNG, detail `high` | image_answer_ok (3) |
| `chat:probe-image-detail-auto` | PNG, detail `auto` | image_answer_ok (3) |
| `chat:probe-image-detail-invalid` | PNG, detail `invalid_detail` | — |
| `chat:probe-image-mime-mismatch` | PNG bytes declared `image/jpeg` | image_answer_ok (3) |
| `chat:probe-image-file-data` | `file` block with PNG `file_data` | image_answer_ok (3) |
| `chat:probe-two-images` | two PNG blocks, two-image prompt | image_answer_ok (6) |
| `chat:probe-image-corrupt` | corrupt data URL | — |
| `chat:probe-image-role-system` | image block in system message | — |
| `chat:probe-image-role-assistant` | image block in assistant message | — |

### Responses (16 new)

| Probe | Request | Facts |
|---|---|---|
| `responses:probe-image-png` | PNG data URL, detail original | image_answer_ok (3) |
| `responses:probe-image-jpeg` | JPEG data URL, detail original | image_answer_ok (3) |
| `responses:probe-image-gif` | GIF data URL, detail original | image_answer_ok (3) |
| `responses:probe-image-webp` | WebP data URL, detail original | image_answer_ok (3) |
| `responses:probe-image-detail-low` | PNG, detail `low` | image_answer_ok (3) |
| `responses:probe-image-detail-high` | PNG, detail `high` | image_answer_ok (3) |
| `responses:probe-image-detail-auto` | PNG, detail `auto` | image_answer_ok (3) |
| `responses:probe-image-detail-invalid` | PNG, detail `invalid_detail` | — |
| `responses:probe-image-developer-role` | role `developer` + input_image | image_answer_ok (3) |
| `responses:probe-image-mime-mismatch` | PNG bytes declared `image/jpeg` | image_answer_ok (3) |
| `responses:probe-image-missing-source` | `input_image` without url/file_id | — |
| `responses:probe-image-two-sources` | `input_image` with image_url + file_id | — |
| `responses:probe-two-images` | two input_image blocks, two-image prompt | image_answer_ok (6) |
| `responses:probe-image-corrupt` | corrupt data URL | — |
| `responses:probe-image-role-system` | input_image in system message | — |
| `responses:probe-image-role-assistant` | input_image in assistant message | — |

### Messages (9 new)

| Probe | Request | Facts |
|---|---|---|
| `messages:probe-image-png` | PNG base64 source | image_answer_ok (3) |
| `messages:probe-image-jpeg` | JPEG base64 source | image_answer_ok (3) |
| `messages:probe-image-gif` | GIF base64 source | image_answer_ok (3) |
| `messages:probe-image-webp` | WebP base64 source | image_answer_ok (3) |
| `messages:probe-image-mime-mismatch` | PNG data, media_type `image/jpeg` | image_answer_ok (3) |
| `messages:probe-two-images` | two image blocks, two-image prompt | image_answer_ok (6) |
| `messages:probe-image-corrupt` | corrupt base64 source | — |
| `messages:probe-image-role-system` | image block in system message | — |
| `messages:probe-image-role-assistant` | image block in assistant message | — |

## Implementation map

- `internal/cases/vision.go`: constants (`VisionRedSquares = 3`,
  `VisionTwoImagesTotal = 6`, prompts), fixture data URL helpers, base64
  helpers, MIME-mismatch/corrupt helpers, `VisionAnswerOK`.
- `internal/cases/vision_fixtures.go`: embedded base64 constants for PNG/JPEG/
  GIF/WebP (generated once with PIL; no runtime image drawing).
- `internal/cases/vision_test.go`: fixture/ahelper/parser tests.
- `internal/chat/probe.go`, `internal/responses/probe.go`,
  `internal/messages/probe.go`: vision body helpers (`chatVisionBody`,
  `responsesVisionBody`, `messagesVisionBody`), image block helpers, fact
  wrappers (`chatImageAnswerOK` etc.), and the probe entries above.
- Per-format `probe_test.go`: fixture profile rejected/facts maps, mock server
  image handling, count assertions, request-shape checks, fact-mismatch tests.
- `internal/cmd/cmd_test.go`: extend the mock to detect image probes, reject
  corrupt / wrong roles / responses missing-or-two sources / invalid detail, and
  return `{"red_squares": <3*images>}` for accepted image requests; update
  probe counts in `profile_test.go` (163), `compatibility_profile_test.go`
  (total 198 = 35+163, probes 163), `compatibility_filter_test.go` (163);
  update per-format `cases_test.go` TestFormat expected lists (chat 56,
  responses 68, messages 39).
- Docs: README (counts + vision list + fact), docs/design.md, SKILL.md;
  `baselines/deepseek-flash/README.md` + `official-contract.md` §9/§10.
- Baseline regeneration: run `profile` per format against DeepSeek official
  (`config.deepseek.yaml` for chat/responses, `config.deepseek.anthropic.yaml`
  for messages), merge probes into `profiles/deepseek-flash.yaml`, review and
  stamp date; rerun `compatibility --profile` self-checks for the three
  `baselines/deepseek-flash/compat-*-profile.json`; record observed vision
  outcomes/facts.

## Baseline validation policy

- Positive vision probes (PNG/JPEG/GIF/WebP, valid detail values, MIME
  mismatch, chat file_data, responses developer role, two images) are
  documented-supported and expected accepted on the official DeepSeek
  baseline. During baseline regeneration, a 4xx with an error object on one of
  these probes is treated as a probable request-shape bug: inspect the error,
  the frozen official docs and the reference-package request shape, fix the
  probe shape before reviewing/stamping the profile, and re-run. Do not bake an
  unreviewed malformed positive probe into the baseline.
- Outcome-only probes (invalid detail, corrupt image, role negatives,
  responses missing/two sources) record whatever accepted/rejected outcome the
  official endpoint returns; no shape iteration unless the response is a 4xx
  without an error object or an unexpected 5xx (`OutcomeUnexpected`), which
  aborts profile generation.
- Record the official outcomes for outcome-only probes in the baseline README /
  `official-contract.md` §10 (e.g. the spike already showed chat system-role
  image accepted 200; the probe records accepted).

## Risks / notes for the builder

- `image_answer_ok` depends on model behaviour: the spike confirmed official
  DeepSeek returns exactly `{"red_squares": 3}` / `{"red_squares": 6}` for the
  chosen fixture and prompt. If the real baseline shows a mismatch for a probe,
  adjust the prompt/fixture or drop the fact for that probe rather than
  loosening `VisionAnswerOK`.
- Real baseline outcomes for role/corrupt/detail-invalid/MIME/missing/two
  sources/developer/file_data are unknown until run; chat system-role image
  already accepted 200 in the spike (probe records it). If an endpoint returns
  4xx without an error object (OutcomeUnexpected), adjust only that probe shape
  or drop its fact, never the framework.
- Adding probes makes older 124-probe profiles report new probes as `NOT_RUN`;
  regenerate baseline profiles after this change (same as the capability slice).
- Profile generation adds 39 image requests (~227 input tokens each in the
  spike): still cheap (~10k input tokens) but slightly slower; `profile`'s
  10-minute context timeout remains sufficient.
- No new dependencies: base64 fixtures embedded in Go; PIL only used offline to
  generate them.

## Out of scope / future work

- External URL image fetch, Files API `file_id`, size/dimension limits.
- Vision semantic grading beyond red-square counting / two-image totals.
- Messages document blocks, audio/video inputs.
- Adding vision to default compatibility cases or a separate CLI command.
