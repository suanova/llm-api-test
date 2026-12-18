# Vision Probe Matrix Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add 39 inline-image vision probes (chat 14, responses 16, messages 9) to the compatibility probe matrix with an `image_answer_ok` fact, update docs, and regenerate the DeepSeek official baseline profile and evidence.

**Architecture:** Extend the existing per-format probe lists with vision request builders and a shared fixture/answer helper in `internal/cases`. Probes reuse `probeCase` -> `profile` YAML v1 -> `JudgeProbe`; positive image probes record `image_answer_ok` on 2xx; outcome-only probes (invalid detail/corrupt/roles/missing-or-two sources) record accepted/rejected. Test mocks detect image blocks to return deterministic `{"red_squares": N}` answers or reject malformed cases. No profile schema or CLI changes.

**Tech Stack:** Go 1.26, cobra, `gopkg.in/yaml.v3`, `httptest`; PIL only offline to generate embedded base64 fixtures.

**Spec:** `docs/superpowers/specs/2026-12-18-vision-probe-matrix-design.md`

## Global Constraints

- Go 1.26; stdlib + `gopkg.in/yaml.v3` only; English code comments and commit messages.
- Run `make verify` and `go test -count=1 ./...` before code commits.
- Profile schema stays `version: 1`; probes stay non-streamed via `SendRaw`; facts only on 2xx with values `"true"` / `"false"`.
- Probe IDs/requests/facts must match the spec inventory exactly. Final probe counts: chat 56, responses 68, messages 39, total 163 (35 default + 163 probes = 198 cases with a full profile).
- Vision probes use thinking-off controls (`chat reasoning_effort: "none"`, `responses reasoning: {"effort":"none"}`, `messages thinking: {"type":"disabled"}`) and 256 output-token caps.
- Fixtures are embedded base64 constants generated once with PIL (240×120 white, three 32×32 red squares at x=24/104/184, y=44..75); no external URLs, Files API `file_id`, or runtime drawing.
- Baseline validation policy (spec): a 4xx-with-error on a documented-supported positive vision probe during official baseline generation is a probable shape bug — fix the probe shape before reviewing/stamping; outcome-only probes record the official outcome; `OutcomeUnexpected` aborts profile generation.

## Review Focus

- A 2xx image response whose answer is wrong (`{"red_squares": 2}`) while the profile expects `image_answer_ok: "true"` must `FAIL` with a fact-mismatch detail (`TestChatProbeImageFactMismatch` in Task 2; parser tests in Task 1).
- Two-image probes expect `{"red_squares": 6}` (not 3): fact must be computed with `want = 6` in all three formats (Tasks 2-4 shape/fact assertions).
- MIME mismatch: PNG bytes declared `image/jpeg` must still be sent as `data:image/jpeg;base64,<PNG>` / messages `media_type: image/jpeg` with PNG data, and the fact expects 3 (Tasks 2-4).
- Corrupt image, role-negative, responses missing/two sources probes are outcome-only: no facts on accepted/rejected responses, mock rejects them deterministically, and request bodies match the spec scaffolding (Tasks 2-4).
- Existing non-image probes and default compatibility cases keep passing (mock image detection only activates when image blocks are present).

---

### Task 1: Shared vision fixtures and answer helper

**Files:**
- Create: `internal/cases/vision_fixtures.go`
- Create: `internal/cases/vision.go`
- Create: `internal/cases/vision_test.go`

**Interfaces:**
- Produces (package `cases`):
  - `const VisionRedSquares = 3`, `const VisionTwoImagesTotal = 6`
  - `const VisionSinglePrompt = "Count the red squares in the image. Return only JSON: {\"red_squares\": <count>}"`
  - `const VisionTwoPrompt = "There are two images. Count the red squares across both images. Return only JSON: {\"red_squares\": <total>}"`
  - `func VisionImageBase64(format string) string` — raw base64 for `png`/`jpeg`/`gif`/`webp`
  - `func VisionImageDataURL(format string) string` — `data:<media>;base64,<b64>`
  - `func VisionPNGDeclaredAsJPEGDataURL() string` — `data:image/jpeg;base64,<PNG base64>`
  - `func VisionCorruptDataURL() string` — `data:image/png;base64,not-valid-base64!!!`
  - `func VisionAnswerOK(content string, want int) bool` — trim; JSON decode `{"red_squares": number}` == want; fallback substring first `{`..last `}`; fallback exact trimmed integer equal to want.

**Steps:**

- [ ] **Step 1: Generate fixture base64 constants** (run once, copy output into `vision_fixtures.go`):
  ```python
  from PIL import Image, ImageDraw
  import base64, io
  im = Image.new('RGB', (240, 120), 'white')
  d = ImageDraw.Draw(im)
  for x in (24, 104, 184):
      d.rectangle([x, 44, x + 31, 75], fill=(220, 20, 20))
  for fmt, name in [('PNG', 'png'), ('JPEG', 'jpeg'), ('GIF', 'gif'), ('WEBP', 'webp')]:
      b = io.BytesIO(); im.save(b, format=fmt)
      print(name, len(b.getvalue()))
      print(base64.b64encode(b.getvalue()).decode())
  ```
  Expected sizes ≈ png 436 / jpeg 1937 / gif 546 / webp 306 bytes.

- [ ] **Step 2: Write the failing tests** in `internal/cases/vision_test.go`:
  - `TestVisionFixtures`: each `VisionImageDataURL(format)` starts with the right `data:image/<media>;base64,`, decodes with `base64.StdEncoding` to non-empty bytes; magic bytes match format (`\x89PNG`, `\xff\xd8`, `GIF8`, `RIFF`+`WEBP` at offset 8); `VisionPNGDeclaredAsJPEGDataURL` starts `data:image/jpeg;base64,` and decodes to PNG magic; `VisionCorruptDataURL` does not decode as valid base64.
  - `TestVisionAnswerOK`: `{"red_squares": 3}` with want 3 true; ` {"red_squares": 3} ` true; `{"red_squares": 6}` with want 6 true; with want 3 false; prose/fence wrapper `Here:\n```json\n{"red_squares": 3}\n```` true; bare `3` true; `three`, empty, `{"count": 3}`, garbage all false.
  - Run: `go test ./internal/cases -run Vision` — expected FAIL (undefined symbols).

- [ ] **Step 3: Implement** `internal/cases/vision_fixtures.go` (constants `visionPNGBase64` etc.) and `internal/cases/vision.go` per the Interfaces block. `VisionAnswerOK` tries the trimmed content, then first-`{`..last-`}` substring, then `strings.TrimSpace(content) == strconv.Itoa(want)`.
  - Run: `go test ./internal/cases -run Vision` — expected PASS.

- [ ] **Step 4: Verify and commit**
  - `make verify`; `make test`.
  - `git add internal/cases/vision.go internal/cases/vision_fixtures.go internal/cases/vision_test.go`
  - `git commit -m "feat(cases): add shared vision fixtures and answer matcher"`

---

### Task 2: Chat vision probes and shared mock vision handling

**Files:**
- Modify: `internal/chat/probe.go`
- Modify: `internal/chat/probe_test.go`
- Modify: `internal/chat/cases_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Consumes: `cases.Vision*` helpers from Task 1.
- Produces (chat, unexported in `internal/chat/probe.go`):
  - `chatImageURLBlock(dataURL, detail string) map[string]any` — `{"type":"image_url","image_url":{"url":dataURL,"detail":detail}}`
  - `chatFileImageBlock(dataURL, filename string) map[string]any` — `{"type":"file","file_data":dataURL,"filename":filename}`
  - `chatVisionBody(messages []any) func(model string) map[string]any` — `chatCapabilityBody(model, "")` with `messages` replaced, `reasoning_effort: "none"`.
  - `chatImageAnswerOK(want int) func(*Result) map[string]string` — 2xx guard; `{"image_answer_ok": "true"|"false"}` from `cases.VisionAnswerOK(res.Content, want)`.
  - 14 chat probes exactly per spec §"Chat (14 new)".
- Produces (cmd tests, package `cmd`):
  - `type visionStats struct { Images int; Corrupt, InvalidDetail, BadRole, MissingSource, TwoSources bool }`
  - `func visionStatsFromBody(raw map[string]json.RawMessage) visionStats` — walks top-level `messages`/`input` arrays; inspects content blocks:
    - `image_url`: `image_url.url` data URL (base64 decode must succeed; failure → `Corrupt`), `detail` must be `low|high|original|auto` (else `InvalidDetail`), `Images++`;
    - `input_image`: `image_url` string and/or `file_id`; neither → `MissingSource`; both → `TwoSources`; data URL decode failure → `Corrupt`; validate `detail`; `Images++`;
    - `file`: `file_data` data URL (`data:image/` prefix) → validate base64, `Images++`;
    - `image`: `source.type == "base64"` with `data` → base64 decode failure → `Corrupt`, `Images++`;
    - any image block in a `system` or `assistant` role message/item → `BadRole = true`.
  - `func probeVisionReject(path string, raw map[string]json.RawMessage) (msg, param string)` — returns rejection text for `Corrupt`, `InvalidDetail`, `BadRole`, `MissingSource`, `TwoSources` in that order, called in `apiMockHandler` after `probeCapabilityReject`.

**Steps:**

- [ ] **Step 1: Write failing chat tests** in `internal/chat/probe_test.go`:
  - Extend `chatProbeProfile()` rejected map: `chat:probe-image-detail-invalid`, `chat:probe-image-corrupt`, `chat:probe-image-role-system`, `chat:probe-image-role-assistant`. Facts map: `{"image_answer_ok": "true"}` for `probe-image-png/jpeg/gif/webp`, `probe-image-detail-low/high/auto`, `probe-image-mime-mismatch`, `probe-image-file-data`, `probe-two-images`.
  - Extend `newChatProbeServer` with image rules: reject invalid detail, corrupt data URL, image blocks in system/assistant roles; otherwise if image blocks are present return a JSON response with content `{"red_squares": N}` where N = 3 × image count (blocks of type `image_url` or `file`).
  - Change `TestChatProbesMatchProfile` expected count 42 -> 56.
  - Add request-shape checks for all 14 probes: PNG block url prefix `data:image/png;base64,` + detail `original`; webp prefix; detail-low `low`; detail-invalid `invalid_detail`; mime-mismatch url prefix `data:image/jpeg;base64,iVBOR`; file-data block `type:"file"` with `file_data` prefix `data:image/png;base64,` and filename `probe.png`; two-images has 2 blocks and text `cases.VisionTwoPrompt`; role-system first message role `system` with image block followed by a `user` message containing `Reply with OK.`; role-assistant second message role `assistant` with image block preceded by user; corrupt url contains `not-valid-base64`.
  - Add `TestChatProbeImageFactMismatch`: server returns content `{"red_squares": 2}` (2xx) for `chat:probe-image-png`; profile expects `image_answer_ok: "true"`; assert `FAIL` and detail contains `fact image_answer_ok`.
  - Run: `go test ./internal/chat -run Probes` — expected FAIL (count 42 != 56 / probes missing).

- [ ] **Step 2: Implement chat vision probes** in `internal/chat/probe.go` per Interfaces; append the 14 entries in the spec order at the end of `probeCases`. Single-image probes use `cases.VisionSinglePrompt`; two-image uses `cases.VisionTwoPrompt`; expected facts 3 except `probe-two-images` (6).
  - Run: `go test ./internal/chat -run Probes` — expected PASS.

- [ ] **Step 3: Extend cmd mock and counts** in `internal/cmd/cmd_test.go`:
  - Add `visionStatsFromBody` and `probeVisionReject` (Interfaces above) near the other probe helpers; add `encoding/base64` import.
  - In `apiMockHandler`, after the `probeCapabilityReject` call add `probeVisionReject`.
  - In `chatPayload`, after the scenario check, if `st := visionStatsFromBody(raw); st.Images > 0` return `chatText(fmt.Sprintf("{\"red_squares\": %d}", 3*st.Images), false)`.
  - Update counts: `profile_test.go` 124 -> 138 probes and `"138 probes"`; `compatibility_profile_test.go` total 159 -> 173 (`35 + 138`) and probes 124 -> 138; `compatibility_filter_test.go` probes 124 -> 138 and `kept["chat"]` 53 -> 67.
  - Update `internal/chat/cases_test.go` TestFormat expected list: append the 14 probe IDs in `probeCases` order (`chat:probe-image-png`, `-jpeg`, `-gif`, `-webp`, `-detail-low`, `-detail-high`, `-detail-auto`, `-detail-invalid`, `-mime-mismatch`, `-file-data`, `-two-images`? exact order: png, jpeg, gif, webp, detail-low, detail-high, detail-auto, detail-invalid, mime-mismatch, file-data, two-images, corrupt, role-system, role-assistant).
  - Run: `go test ./internal/cmd`; `go test ./internal/chat` — expected PASS.

- [ ] **Step 4: Verify and commit**
  - `make verify`; `make test`.
  - `git add internal/chat/probe.go internal/chat/probe_test.go internal/chat/cases_test.go internal/cmd/cmd_test.go internal/cmd/profile_test.go internal/cmd/compatibility_profile_test.go internal/cmd/compatibility_filter_test.go`
  - `git commit -m "feat(probes): add chat vision probes"`

---

### Task 3: Responses vision probes

**Files:**
- Modify: `internal/responses/probe.go`
- Modify: `internal/responses/probe_test.go`
- Modify: `internal/responses/cases_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Consumes: Task 1 helpers; Task 2 `visionStatsFromBody` / `probeVisionReject`.
- Produces (responses, unexported in `internal/responses/probe.go`):
  - `responsesInputTextBlock(text string) map[string]any` — `{"type":"input_text","text":text}`
  - `responsesInputImageBlock(dataURL, detail string) map[string]any` — `{"type":"input_image","image_url":dataURL,"detail":detail}`
  - `responsesVisionBody(items []any) func(model string) map[string]any` — `responsesCapabilityBody(model, "")` with `input` = items (base already has `reasoning: {"effort":"none"}`); a single-message probe passes `[]any{map[string]any{"role": "user", "content": content}}`.
  - `responsesImageAnswerOK(want int) func(*Result) map[string]string` — 2xx guard + `cases.VisionAnswerOK(res.Content, want)`.
  - 16 responses probes exactly per spec §"Responses (16 new)"; role-system/assistant and developer shapes use the spec scaffolding (developer single item; role negatives two-item with user turn `"Reply with OK."`; missing source `{"type":"input_image"}`; two sources adds `"file_id":"file-api-probe"`).

**Steps:**

- [ ] **Step 1: Write failing responses tests** in `internal/responses/probe_test.go`:
  - Rejected map add: `probe-image-detail-invalid`, `probe-image-corrupt`, `probe-image-role-system`, `probe-image-role-assistant`, `probe-image-missing-source`, `probe-image-two-sources`. Facts map: `image_answer_ok: "true"` for png/jpeg/gif/webp, detail-low/high/auto, developer-role, mime-mismatch, two-images.
  - Extend `newResponsesProbeServer` with image rules (reject invalid detail/corrupt/bad role/missing source/two sources; valid images return output message content `{"red_squares": N}` with N = 3 × image count).
  - Count 52 -> 68.
  - Request-shape checks: PNG `input_image.image_url` prefix and `detail`; `probe-image-developer-role` has item role `developer` with image; `probe-image-missing-source` block has no `image_url`/`file_id`; `probe-image-two-sources` block has both; `probe-image-role-system` first item role system with image + second user `Reply with OK.`; role-assistant second item role assistant; `probe-two-images` has 2 input_image blocks and `cases.VisionTwoPrompt`.
  - Add `TestResponsesProbeImageFactMismatch` (server returns `{"red_squares": 2}` for `probe-image-png` -> FAIL `fact image_answer_ok`).
  - Run: `go test ./internal/responses -run Probes` — expected FAIL.

- [ ] **Step 2: Implement responses vision probes** in `internal/responses/probe.go` (helpers + 16 entries in spec order: png, jpeg, gif, webp, detail-low, detail-high, detail-auto, detail-invalid, developer-role, mime-mismatch, missing-source, two-sources, two-images, corrupt, role-system, role-assistant).
  - Run: `go test ./internal/responses -run Probes` — expected PASS.

- [ ] **Step 3: Extend responses mock payload and counts** in `internal/cmd/cmd_test.go`:
  - In `responsesPayload`, after the scenario check, if `st := visionStatsFromBody(raw); st.Images > 0` return `textPayload(fmt.Sprintf("{\"red_squares\": %d}", 3*st.Images))`.
  - Counts: `profile_test.go` 138 -> 154 (`"154 probes"`); `compatibility_profile_test.go` total 173 -> 189 (`35 + 154`), probes 138 -> 154; `compatibility_filter_test.go` probes 138 -> 154.
  - Update `internal/responses/cases_test.go` TestFormat list with the 16 IDs in order.
  - Run: `go test ./internal/cmd`; `go test ./internal/responses` — expected PASS.

- [ ] **Step 4: Verify and commit**
  - `make verify`; `make test`.
  - `git add internal/responses/probe.go internal/responses/probe_test.go internal/responses/cases_test.go internal/cmd/cmd_test.go internal/cmd/profile_test.go internal/cmd/compatibility_profile_test.go internal/cmd/compatibility_filter_test.go`
  - `git commit -m "feat(probes): add responses vision probes"`

---

### Task 4: Messages vision probes

**Files:**
- Modify: `internal/messages/probe.go`
- Modify: `internal/messages/probe_test.go`
- Modify: `internal/messages/cases_test.go`
- Modify: `internal/cmd/cmd_test.go`
- Modify: `internal/cmd/profile_test.go`
- Modify: `internal/cmd/compatibility_profile_test.go`
- Modify: `internal/cmd/compatibility_filter_test.go`

**Interfaces:**
- Consumes: Task 1 helpers; Task 2 `visionStatsFromBody` / `probeVisionReject`.
- Produces (messages, unexported in `internal/messages/probe.go`):
  - `messagesTextBlock(text string) map[string]any` — `{"type":"text","text":text}`
  - `messagesImageBlock(mediaType, data string) map[string]any` — `{"type":"image","source":{"type":"base64","media_type":mediaType,"data":data}}`
  - `messagesVisionBody(messages []any) func(model string) map[string]any` — `messagesCapabilityBody(model, "")` with `messages` = messages (base already has `thinking: {"type":"disabled"}`).
  - `messagesImageAnswerOK(want int) func(*Result) map[string]string` — 2xx guard + `cases.VisionAnswerOK(res.Content, want)`.
  - 9 messages probes exactly per spec §"Messages (9 new)"; role negatives use the two-message scaffolding (`system`/`assistant` image message + `user` `"Reply with OK."` or preceded user).

**Steps:**

- [ ] **Step 1: Write failing messages tests** in `internal/messages/probe_test.go`:
  - Rejected map add: `probe-image-corrupt`, `probe-image-role-system`, `probe-image-role-assistant`. Facts map: `image_answer_ok: "true"` for png/jpeg/gif/webp, mime-mismatch, two-images.
  - Extend `newMessagesProbeServer` with image rules (reject corrupt base64, image in system/assistant roles; valid images return `{"red_squares": N}` with N = 3 × image count).
  - Count 30 -> 39.
  - Request-shape checks: `probe-image-png` image source `{type:base64, media_type:image/png, data:...}`; `probe-image-webp` media_type `image/webp`; `probe-image-mime-mismatch` media_type `image/jpeg` with PNG base64 (`iVBOR` prefix); `probe-two-images` two blocks and `cases.VisionTwoPrompt`; `probe-image-role-system` messages[0].role `system` with image block + messages[1] user `Reply with OK.`; role-assistant messages[1].role `assistant` with image block; corrupt data contains `not-valid-base64`.
  - Add `TestMessagesProbeImageFactMismatch` (server returns `{"red_squares": 2}` for `probe-image-png` -> FAIL `fact image_answer_ok`).
  - Run: `go test ./internal/messages -run Probes` — expected FAIL.

- [ ] **Step 2: Implement messages vision probes** in `internal/messages/probe.go` (helpers + 9 entries in spec order: png, jpeg, gif, webp, mime-mismatch, two-images, corrupt, role-system, role-assistant).
  - Run: `go test ./internal/messages -run Probes` — expected PASS.

- [ ] **Step 3: Extend messages mock payload and counts** in `internal/cmd/cmd_test.go`:
  - In `messagesPayload`, after the scenario check, if `st := visionStatsFromBody(raw); st.Images > 0` return `textPayload(fmt.Sprintf("{\"red_squares\": %d}", 3*st.Images))`.
  - Counts: `profile_test.go` 154 -> 163 (`"163 probes"`); `compatibility_profile_test.go` total 189 -> 198 (`35 + 163`), probes 154 -> 163; `compatibility_filter_test.go` probes 154 -> 163.
  - Update `internal/messages/cases_test.go` TestFormat list with the 9 IDs in order.
  - Run: `go test ./internal/cmd`; `go test ./internal/messages` — expected PASS.

- [ ] **Step 4: Verify and commit**
  - `make verify`; `make test`.
  - `git add internal/messages/probe.go internal/messages/probe_test.go internal/messages/cases_test.go internal/cmd/cmd_test.go internal/cmd/profile_test.go internal/cmd/compatibility_profile_test.go internal/cmd/compatibility_filter_test.go`
  - `git commit -m "feat(probes): add messages vision probes"`

---

### Task 5: Documentation updates

**Files:**
- Modify: `README.md` (compatibility row; probe matrix section)
- Modify: `docs/design.md` (probe matrix paragraph)
- Modify: `.claude/skills/llm-api-test/SKILL.md` (compatibility row; `list` comment; probe matrix section)

**Steps:**

- [ ] **Step 1: README.md** — counts 124 -> 163 probes (chat 56 / responses 68 / messages 39) in the compatibility row and probe table; add vision domains to the probe table (formats PNG/JPEG/GIF/WebP, detail low/high/auto/invalid, MIME mismatch, chat file_data, responses developer role, two images, corrupt, role negatives, responses missing/two sources); add `image_answer_ok` to the facts sentence; note vision probes use 256-token caps/thinking-off and inline base64 fixtures; profile generation now runs 163 probes (~3-4 min).
- [ ] **Step 2: docs/design.md** — update the probe matrix bullet to 163 probes (chat 56, responses 68, messages 39), adding the vision domain and `image_answer_ok` fact.
- [ ] **Step 3: SKILL.md** — update compatibility row and `list` comment counts (35 default + 163 probes), add vision probes + `image_answer_ok` fact to the probe matrix paragraph.
- [ ] **Step 4: Verify and commit** — `make verify`; `make test`; then:
  `git add README.md docs/design.md .claude/skills/llm-api-test/SKILL.md && git commit -m "docs: document vision probes"`

---

### Task 6: Regenerate the DeepSeek baseline profile and evidence

**Files:**
- Modify: `profiles/deepseek-flash.yaml`
- Modify: `baselines/deepseek-flash/compat-chat-profile.json`
- Modify: `baselines/deepseek-flash/compat-responses-profile.json`
- Modify: `baselines/deepseek-flash/compat-messages-profile.json`
- Modify: `baselines/deepseek-flash/README.md`
- Modify: `baselines/deepseek-flash/official-contract.md`

**Steps:**

- [ ] **Step 1: Build and generate per-format profiles** (`make build`; use `git rev-parse --short HEAD` as the provenance hash for Task 6 docs):
  ```bash
  ./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format chat -o /tmp/vision.chat.yaml
  ./llm-api-test profile -c upstream.config/config.deepseek.yaml --api-format responses -o /tmp/vision.responses.yaml
  ./llm-api-test profile -c upstream.config/config.deepseek.anthropic.yaml --api-format messages -o /tmp/vision.messages.yaml
  ```
  Expected counts: chat 56, responses 68, messages 39. Apply the Baseline validation policy: if a positive vision probe gets 4xx-with-error, inspect error/docs/reference shape and fix the probe before continuing; re-run that format. Outcome-only probes record whatever official returns.
- [ ] **Step 2: Merge into `profiles/deepseek-flash.yaml`** — merge the three `probes` maps into the existing file; keep version/model/source; set `generated` to the latest timestamp, `reviewed: 2026-12-18`, and update `review_note` to mention 163 probes (sampling + capability + vision) across the three official surfaces. Verify `len(probes) == 163`.
- [ ] **Step 3: Self-check and refresh evidence**
  ```bash
  ./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format chat --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-chat-profile.json
  ./llm-api-test compatibility -c upstream.config/config.deepseek.yaml --api-format responses --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-responses-profile.json
  ./llm-api-test compatibility -c upstream.config/config.deepseek.anthropic.yaml --api-format messages --profile profiles/deepseek-flash.yaml -o baselines/deepseek-flash/compat-messages-profile.json
  ```
  Verify all 163 probe cases are PASS in the JSON (chat exit code may still be 1 from known `chat:invalid-param`). Inspect new vision outcomes/facts and record them:
  - `baselines/deepseek-flash/README.md`: profile count 163, add vision results section (accepted/rejected outcomes + image_answer_ok facts, e.g. detail invalid 422, corrupt 400, role system/assistant outcomes, mime mismatch, developer role, missing/two sources), update tool provenance to the Task 5 code commit hash, update "Not in this baseline yet" (vision now covered; remaining gaps listed in §9).
  - `baselines/deepseek-flash/official-contract.md` §9: mark vision covered; remaining vision gaps external URL/Files API/size limits; §10: add observed vision doc-vs-baseline findings.
- [ ] **Step 4: Verify and commit** — `make verify`; `go test -count=1 ./...`; then `git add profiles/deepseek-flash.yaml baselines/deepseek-flash && git commit -m "docs(baseline): regenerate deepseek-flash profile with vision probes"`

---

### Task 7: Final branch checks

- [ ] **Step 1: Full verification** — `make verify` and `go test -count=1 ./...` green.
- [ ] **Step 2: PR base** — branch `feat/vision-probes` is based on `upstream/main` (`6c7bd0c` after PR #30); no open dependency; note it for the PR.
- [ ] **Step 3:** Hand off to finishing-a-development-branch (fresh whole-branch review then user push/PR choice).
