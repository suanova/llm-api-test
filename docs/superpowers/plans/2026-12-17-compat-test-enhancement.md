# Compatibility Test Enhancement Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Upgrade `llm-api-test compatibility` from a 17-case pass/fail smoke test into a 35-case acceptance check with a four-state verdict model, negative/error-contract cases, real tool-call closure, stream/usage assertions, and per-exchange JSON evidence.

**Architecture:** Extend the existing per-format packages in place. `internal/registry` gains the verdict/intent model and a shared `Exchange` evidence type; each format client (`chat`, `responses`, `messages`) fills the exchange on every request (success, HTTP error, transport error) and gains a raw-body send path with auth-mode control; new cases live in the format packages and use small shared helpers in `internal/cases`; the runner and JSON report expose verdict/intent/evidence.

**Tech Stack:** Go (stdlib only), cobra CLI, `go test ./...`, `httptest` mock servers.

**Spec:** `docs/superpowers/specs/2026-12-17-compat-test-enhancement-design.md`

## Global Constraints

- No new Go dependencies; standard library only.
- Code comments in English.
- Run `make verify` and `make test` before every code commit; both must pass.
- Keep existing stable case IDs and existing positive assertions unchanged.
- Generic protocol contract only — no DeepSeek-V4.1-Flash-specific fields (`thinking`, `reasoning_effort` mapping, `prefix`, `mcp_servers`, ...).
- Exact enum strings: verdicts `PASS`/`FAIL`/`INCONCLUSIVE`/`NOT_RUN`; intents `positive`/`negative`/`probe`.
- Work in worktree `/home/skeeey/workspace/llm-api-test/.claude/worktrees/compat-enhancement`, branch `worktree-compat-enhancement`.
- Final compatibility case order per format:
  - chat (11): `basic`, `system-message`, `response_format`, `seed`, `tool-call`, `stream-usage`, `auth-invalid`, `auth-missing`, `missing-model`, `missing-required`, `invalid-param`
  - responses (13): `basic`, `instructions`, `reasoning`, `text.format`, `text.verbosity`, `prompt_cache_key`, `tool-call`, `stream-usage`, `auth-invalid`, `auth-missing`, `missing-model`, `missing-required`, `invalid-param`
  - messages (11): `basic`, `system`, `thinking`, `cache_control`, `tool-use`, `stream-usage`, `auth-invalid`, `auth-missing`, `missing-model`, `missing-required`, `invalid-param`

## Review Focus

1. **Non-JSON error body** (HTML 401 page, plain text, JSON without `error` key): a negative case must end `FAIL` ("without error object"), never panic or PASS. Test: `JudgeRejection` table (Task 2) and negative-case FAIL tests (Task 6).
2. **Stream breaks after HTTP 200** (read error, connection reset, context deadline before the completion marker): verdict `INCONCLUSIVE` via `Exchange.Incomplete`, not FAIL and not PASS. Test: transport-error tests in Tasks 3, 4, 5.
3. **Fragmented streamed tool calls** (chat `delta.tool_calls` split across chunks by `index`; messages `content_block_start` with `input:{}` plus `input_json_delta`): assembled arguments must equal `{"location":"Shanghai"}`. Test: client tests in Tasks 3 and 5, tool cases in Task 7.
4. **Split stream usage** (chat usage-only final chunk; messages `message_start` input tokens + `message_delta` output tokens): merged usage must satisfy the protocol usage rules, no false "usage missing". Test: Tasks 3, 5, 8.
5. **Thinking/reasoning history in tool closure** (chat `reasoning_content`, messages `thinking`+`signature` blocks, responses output items): the closure request must replay them. Test: Task 7 per-format tests.

---

### Task 1: Verdict, intent and result model

**Files:**
- Modify: `internal/registry/registry.go`
- Create: `internal/registry/exchange.go`
- Modify: `internal/cases/cases.go`
- Modify: `internal/runner/runner.go`
- Modify: `internal/runner/json.go`
- Modify: `internal/cmd/compatibility.go`
- Modify: all 17 existing case files in `internal/chat/`, `internal/responses/`, `internal/messages/` (add `Intent()`)
- Test: `internal/runner/metrics_test.go`, `internal/runner/json_test.go`, `internal/chat/cases_test.go`, `internal/responses/cases_test.go`, `internal/messages/cases_test.go`

**Interfaces:**
- Produces:
```go
// internal/registry/registry.go
type CompatVerdict string
const (
    VerdictPass         CompatVerdict = "PASS"
    VerdictFail         CompatVerdict = "FAIL"
    VerdictInconclusive CompatVerdict = "INCONCLUSIVE"
    VerdictNotRun       CompatVerdict = "NOT_RUN"
)
type CompatIntent string
const (
    IntentPositive CompatIntent = "positive"
    IntentNegative CompatIntent = "negative"
    IntentProbe    CompatIntent = "probe"
)
type CompatResult struct {
    Verdict   CompatVerdict
    Detail    string
    Raw       string
    Exchanges []Exchange
}
func (r *CompatResult) Pass() bool { return r.Verdict == VerdictPass }
type CompatCase interface {
    ID() string
    Name() string
    Desc() string
    Intent() CompatIntent
    Run(ctx context.Context, model string) *CompatResult
}

// internal/registry/exchange.go
type AuthMode int
const (
    AuthDefault AuthMode = iota
    AuthMissing
    AuthInvalid
)
const InvalidCredential = "invalid-test-credential"
type Exchange struct {
    Request     json.RawMessage `json:"request,omitempty"`
    HTTPStatus  int             `json:"http_status"`
    Finish      string          `json:"finish,omitempty"`
    Terminal    string          `json:"terminal,omitempty"`
    Usage       json.RawMessage `json:"usage,omitempty"`
    UsageIssues []string        `json:"usage_issues,omitempty"`
    Error       json.RawMessage `json:"error,omitempty"`
    Err         string          `json:"err,omitempty"`
    Incomplete  bool            `json:"incomplete,omitempty"`
    TimingMS    TimingMS        `json:"timing_ms"`
    Raw         string          `json:"raw,omitempty"`
}
type TimingMS struct {
    TTFBMS  int64 `json:"ttfb_ms,omitempty"`
    TTFTMS  int64 `json:"ttft_ms,omitempty"`
    TotalMS int64 `json:"total_ms"`
}
func TimingMSFrom(m Metrics) TimingMS // TTFB->TTFBMS, TTFT->TTFTMS, Total->TotalMS (ms)

// internal/cases/cases.go
func Inconclusive(format string, args ...any) *registry.CompatResult
```
- `cases.Pass`, `cases.Fail`, `cases.FailRaw` keep their signatures and set `Verdict` (`VerdictPass` / `VerdictFail`).
- `runner.RunCompat`: when the first case verdict != `PASS`, remaining cases get `VerdictNotRun`, detail `skipped: basic failed`.
- `runner.AnyFailed`: true when any case verdict != `PASS` (strict; matches report `support`).
- `runner.CompatJSONCase` becomes `{ID, Name, Intent, Verdict, Support bool, Detail, Evidence []registry.Exchange}`; `CompatJSONReport.Support` stays "every case PASS".
- `cmd/compatibility.go` prints `string(r.Verdict)` for each case.

- [ ] **Step 1: Update the failing tests for the new model**

In `internal/runner/metrics_test.go`:
- `fakeCase.res` literals use `Verdict: registry.VerdictFail` / `Verdict: registry.VerdictPass`; add `func (f *fakeCase) Intent() registry.CompatIntent { return registry.IntentPositive }`.
- `TestRunCompatGating` asserts `results[1].Result.Verdict == registry.VerdictNotRun` and detail `skipped: basic failed`, and `AnyFailed(results)` true.
- Add `TestRunCompatInconclusiveIsNotPass`: basic PASS, second case `{Verdict: registry.VerdictInconclusive}` -> `AnyFailed` true; both executed.
- In `internal/runner/json_test.go` add `TestBuildCompatJSONVerdictIntentEvidence`: results `[{case: fake with IntentNegative, result: {Verdict: VerdictPass, Exchanges: []registry.Exchange{{HTTPStatus: 401, Error: json.RawMessage(`{"message":"bad key"}`)}}}}]`; assert `j.Cases[0].Intent == "negative"`, `.Verdict == "PASS"`, `.Support == true`, `len(Evidence) == 1`, `json.Marshal(j)` contains `"http_status":401` and `"intent":"negative"`.
- Update every `res.Pass` in the format `cases_test.go` files to `res.Pass()`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./...`
Expected: compile errors for missing `Verdict`, `Intent`, `Exchange`, `Pass()`.

- [ ] **Step 3: Implement the registry, cases, runner, JSON and cmd changes**

- `internal/registry/exchange.go`: types above; `TimingMSFrom` rounds durations to ms (`d.Milliseconds()`).
- `internal/registry/registry.go`: add verdict/intent constants, `CompatResult` fields + `Pass()` method, `Intent()` on `CompatCase`.
- `internal/cases/cases.go`: set `Verdict` in `Pass`/`Fail`/`FailRaw`; add `Inconclusive`.
- `internal/runner/runner.go`: gating uses `VerdictPass`; skipped result uses `VerdictNotRun`; `AnyFailed` checks `Verdict != VerdictPass`.
- `internal/runner/json.go`: new `CompatJSONCase` fields; `BuildCompatJSON` copies `string(r.Case.Intent())`, `string(r.Result.Verdict)`, `Exchanges`; `Support` uses `r.Result.Pass()`.
- `internal/cmd/compatibility.go`: `status(r)` returns `string(r.Verdict)`.
- Add `func (c *XxxCase) Intent() registry.CompatIntent { return registry.IntentPositive }` to all 17 existing case types (chat: basic, system-message, response_format, seed, tool-call; responses: basic, instructions, reasoning, text.format, text.verbosity, prompt_cache_key, tool-call; messages: basic, system, thinking, cache_control, tool-use).
- Update `.Pass` field accesses in tests to `.Pass()` or `Verdict` checks.

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS, 0 lint issues.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(compat): add verdict, intent and exchange model"
```

---

### Task 2: Shared exchange helpers

**Files:**
- Modify: `internal/httpx/httpx.go`
- Modify: `internal/openai/client.go`
- Create: `internal/cases/compat.go`
- Test: `internal/httpx/httpx_test.go`, `internal/openai/client_test.go`, `internal/cases/compat_test.go`

**Interfaces:**
- Produces:
```go
// internal/httpx
func JSONMember(raw []byte, key string) json.RawMessage // top-level member of a JSON object; nil when absent or not JSON

// internal/openai
func (c *Client) DoAuth(ctx context.Context, path string, body []byte, auth registry.AuthMode) (*http.Response, error)
func (c *Client) PostJSONRaw(ctx context.Context, path string, raw []byte, auth registry.AuthMode) (int, []byte, error)

// internal/cases/compat.go
const (
    ToolClosurePrompt = `Call get_weather exactly once with location "Shanghai". After the tool result arrives, reply with exactly the receipt text.`
    ToolReceipt       = "RCPT_91"
)
func PassEx(exchanges []registry.Exchange, detail string) *registry.CompatResult
func FailEx(exchanges []registry.Exchange, format string, args ...any) *registry.CompatResult
func JudgeRejection(ex registry.Exchange) *registry.CompatResult
func ValidErrorMember(raw json.RawMessage) bool
func CheckToolArgs(raw []byte) error
```
- `PassEx` sets `VerdictPass`, `Detail`, `Raw` = last exchange `Raw`, `Exchanges`.
- `FailEx` sets `VerdictInconclusive` when the last exchange has `Incomplete == true`, else `VerdictFail`; also copies `Raw`.
- `JudgeRejection`: `HTTPStatus == 0 || Incomplete` -> `INCONCLUSIVE` (`did not complete: <Err>`); `408`/`429` -> `INCONCLUSIVE` (`HTTP <n>; rejection not verified`); other 4xx -> `PASS` `rejected as expected (HTTP <n>, error present)` when `ValidErrorMember(ex.Error)`, else `FAIL` `rejected (HTTP <n>) without error object`; 2xx/3xx/5xx -> `FAIL` `expected rejection, got HTTP <n>`. Every branch attaches `[]registry.Exchange{ex}`.
- `ValidErrorMember`: valid JSON value, non-null, non-empty string, non-empty object, or non-empty array; scalars (number/bool) count as valid.
- `CheckToolArgs`: `json.Unmarshal` into `map[string]any`; require `location == "Shanghai"` (return an error naming the actual value otherwise).
- `openai.DoAuth`: `AuthDefault` -> `Authorization: Bearer <c.APIKey>`; `AuthInvalid` -> `Authorization: Bearer <registry.InvalidCredential>`; `AuthMissing` -> omit the header. `Do` and `PostJSON` delegate with `AuthDefault`.

- [ ] **Step 1: Write failing tests**
- `internal/httpx/httpx_test.go`: `TestJSONMember` — `{"usage":{"a":1},"error":null}` returns raw member for `usage`, `"null"` for `error`, nil for absent key, nil for non-JSON input.
- `internal/openai/client_test.go`: `TestDoAuthModes` — httptest server echoes `Authorization` header; assert `AuthDefault` sends `Bearer test-key`, `AuthInvalid` sends `Bearer invalid-test-credential`, `AuthMissing` sends empty header; `TestPostJSONRaw` posts an exact raw body and returns status/body.
- `internal/cases/compat_test.go`: table `TestJudgeRejection` with exact cases — 400 + `{"error":{"type":"invalid_request_error"}}` -> PASS; 401 + `{"error":"unauthorized"}` -> PASS; 400 + `{"error":{}}` -> FAIL; 400 + HTML `<html>bad</html>` -> FAIL; 400 + `{"detail":"x"}` -> FAIL; 408 -> INCONCLUSIVE; 429 -> INCONCLUSIVE; 500 -> FAIL; 302 -> FAIL; 200 -> FAIL; `{Incomplete: true}` -> INCONCLUSIVE. Plus `TestValidErrorMember`, `TestFailExIncompleteBecomesInconclusive`, `TestCheckToolArgs` (`{"location":"Shanghai"}` nil; `{"location":"Beijing"}` error; `not json` error).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/httpx ./internal/openai ./internal/cases`
Expected: compile errors / failures.

- [ ] **Step 3: Implement helpers**

Implement the signatures above. `JSONMember` unmarshals into `map[string]json.RawMessage` and returns `m[key]`; non-object input returns nil.

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(compat): add shared exchange, rejection-judge and auth helpers"
```

---

### Task 3: Chat client exchange evidence, auth/raw send, streamed tool-call assembly

**Files:**
- Modify: `internal/chat/client.go`, `internal/chat/stream.go`
- Modify: `internal/chat/basic.go`, `system_message.go`, `response_format.go`, `seed.go`, `tool_call.go` (attach exchanges)
- Test: `internal/chat/cases_test.go`

**Interfaces:**
- Produces:
```go
// Result gains
Exchange         registry.Exchange
Finish           string
ReasoningContent string
// Request gains
ToolChoice string // json:"tool_choice,omitempty"
// Message gains
ToolCalls        []ToolCall // json:"tool_calls,omitempty"
ToolCallID       string     // json:"tool_call_id,omitempty"
ReasoningContent string     // json:"reasoning_content,omitempty"
// Client gains
func (c *Client) SendRaw(ctx context.Context, body []byte, auth registry.AuthMode) (*Result, error) // non-streamed raw JSON body
```
- `Send` keeps its signature; streamed chat requests get `StreamOptions: {IncludeUsage: true}` automatically when nil.
- `Result.Exchange` is populated on every response path:
  - plain/stream success: `Request` = marshaled body, `HTTPStatus`, `Finish` (choices[0].finish_reason / stream finish_reason), `Terminal` (stream: join observed markers with `+` among `finish_reason`, `DONE`; non-stream: `Finish` when non-empty), `Usage` raw, `UsageIssues`, `TimingMS`.
  - non-2xx: `HTTPStatus`, `Error = httpx.JSONMember(body, "error")`, `Raw`, `Err`; still return both `res` (non-nil) and the existing `HTTP <n>: ...` error.
  - transport/read error: `Incomplete: true`, `Err`, timing; return `res` (non-nil) and the error.
  - decode error on 2xx: `Incomplete` false, `Err`, return `res` + error.
- `usageIssues` (unexported, chat): raw usage object must have integer `prompt_tokens`, `completion_tokens`, `total_tokens` >= 0; `prompt + completion == total`; absent usage -> `["usage missing"]`.
- Stream parser merges `delta.tool_calls` by `index` into ordered `[]ToolCall` (id/type first non-empty wins, name and arguments accumulate); captures `reasoning_content` into `Result.ReasoningContent`; captures usage from the usage chunk and error objects from error chunks into `Exchange.Error`.
- `Response` choice gains `FinishReason *string`; message gains `ReasoningContent string`.

- [ ] **Step 1: Write failing tests in `internal/chat/cases_test.go`**
- `TestStreamToolCallFragmentsMerged`: SSE chunks — first `tool_calls:[{index:0,id:"call_1",type:"function",function:{name:"get_weather",arguments:"{\"loc"}}]`, second `tool_calls:[{index:1,...}]` not needed; use two chunks for index 0: `"{\"loc"` + `"ation\":\"Shanghai\"}"`; assert `len(res.ToolCalls)==1`, `ID=="call_1"`, `Function.Name=="get_weather"`, arguments == `{"location":"Shanghai"}`.
- `TestStreamReasoningCaptured`: `reasoning_content` deltas `"The"`, `" user"` then content `"Hi"`; assert `res.ReasoningContent == "The user"`, `res.Content == "Hi"`.
- `TestStreamAutoIncludeUsage`: streamed request; mock asserts `req.StreamOptions != nil && req.StreamOptions.IncludeUsage`; non-streamed request must have `StreamOptions == nil` (keep existing plain test expectation).
- `TestExchangeTerminalAndUsagePlain`: non-streamed response with `finish_reason:"stop"` + `usage:{prompt_tokens:10,completion_tokens:5,total_tokens:15}`; assert `Exchange.Finish=="stop"`, `Terminal=="stop"`, `UsageIssues` empty; a second table with `total_tokens: 99` yields one issue mentioning `total_tokens`.
- `TestStreamUsageAndTerminal`: SSE content chunk, finish_reason chunk `{"choices":[{"delta":{},"finish_reason":"stop"}]}`, usage-only final chunk `{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, then `[DONE]`; assert `Exchange.Terminal == "finish_reason+DONE"`, `Exchange.Finish == "stop"`, `Usage` raw captured, `UsageIssues` empty.
- `TestExchangeHTTPError`: 400 body `{"error":{"type":"invalid_request_error","code":"bad","param":"messages"}}`; assert `res != nil`, `err != nil`, `res.Verdict == FAIL` via `BasicCase.Run`, `res.Exchanges[0].HTTPStatus == 400`, `Exchanges[0].Error` contains `"invalid_request_error"`.
- `TestTransportErrorInconclusive`: `httptest.NewServer` closed before the call; `BasicCase.Run` verdict `INCONCLUSIVE`, `Exchanges[0].Incomplete == true`.
- `TestStreamIncompleteOnReadError`: server sends HTTP 200 headers + one content chunk then hijacks/closes the connection without `[DONE]`; assert `BasicCase.Run` verdict `INCONCLUSIVE` (read error -> `Incomplete`) — if the TCP cut surfaces as a clean EOF instead of an error, assert `Exchange.Terminal == ""` is still recorded; keep the test deterministic by using `http.Hijacker` + `Close()` writing a partial `data:` line without terminating newline so the scanner returns a read error.
- `TestSendRawAuthModes`: mock asserts `Authorization` header is absent for `AuthMissing` and equals `Bearer invalid-test-credential` for `AuthInvalid`; response 401 with error JSON -> `res.Exchange.HTTPStatus == 401`, `Error` parsed.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/chat/ -run 'TestStreamToolCallFragmentsMerged|TestStreamReasoningCaptured|TestStreamAutoIncludeUsage|TestExchange|TestTransportErrorInconclusive|TestSendRawAuthModes'`
Expected: compile errors / failures.

- [ ] **Step 3: Implement client/stream changes**

Refactor `sendPlain` to `sendPlainBody(ctx, body, auth)`; `Send` marshals and dispatches; `SendRaw` calls `sendPlainBody(ctx, body, auth)`. Fill `Exchange` in `sendPlainBody` and `sendStream` as specified. Update the five existing chat cases to use `cases.PassEx([]registry.Exchange{res.Exchange}, ...)` / `cases.FailEx(exs, ...)` so evidence is attached (keep detail text identical where tests assert it; retry-on-temperature case appends both exchanges). Add tiny helper `func chatExchanges(res *Result) []registry.Exchange` returning nil when `res == nil`.

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(chat): capture exchange evidence, auth modes and streamed tool-call assembly"
```

---

### Task 4: Responses client exchange evidence, auth/raw send, replay data

**Files:**
- Modify: `internal/responses/client.go`, `internal/responses/stream.go`
- Modify: `internal/responses/basic.go`, `instructions.go`, `reasoning.go`, `text_format.go`, `verbosity.go`, `prompt_cache_key.go`, `tool_call.go`
- Test: `internal/responses/cases_test.go`

**Interfaces:**
- Produces:
```go
// Request
Input      any    // json:"input" — string or item list (was string)
ToolChoice string // json:"tool_choice,omitempty"
// ToolCall gains
CallID string
// Response/OutputItem gain
Status string; CallID string; ID string
// Result gains
Finish      string
OutputItems []json.RawMessage // raw output items for closure replay
Exchange    registry.Exchange
// Client gains
func (c *Client) SendRaw(ctx context.Context, body []byte, auth registry.AuthMode) (*Result, error)
```
- Plain success: `Exchange.Request`, `HTTPStatus`, `Finish = body.status`, `Terminal = Finish when non-empty`, `Usage` raw, `UsageIssues` (require integer `input_tokens`, `output_tokens` >= 0; absent -> `usage missing`), `OutputItems` = raw `output` array elements, `ToolCalls` include `CallID`.
- Stream success: `response.completed` event sets `Terminal = "response.completed"`, `Finish` from `response.status` (when present), usage from `response.usage`; `response.output_item.done` items append to `OutputItems`, `function_call` items include `CallID`; `response.failed` records `Exchange.Error` from `response.error` and returns the existing error text (must still contain the upstream message).
- Non-2xx / transport / decode-error / incomplete handling mirrors chat (Task 3).
- Existing responses cases attach exchanges with `PassEx`/`FailEx`; retry-on-temperature appends both exchanges.
- Stream `response.incomplete` is not a completed terminal; `response.failed` is an error (FAIL).

- [ ] **Step 1: Write failing tests in `internal/responses/cases_test.go`**
- `TestInputItemListMarshals`: request with `Input: []json.RawMessage{cases.MustJSON(map[string]any{"role":"user","content":"hi"})}` marshals `"input":[{"role":"user","content":"hi"}]`; existing string-input tests still pass (interface comparison works).
- `TestStreamToolCallCallIDAndOutputItems`: SSE `response.output_item.done` item `{"type":"function_call","id":"fc_1","call_id":"call_9","name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}`; assert `res.ToolCalls[0].CallID == "call_9"`, `len(res.OutputItems) == 1`, and `res.OutputItems[0]` contains `"call_9"`.
- `TestExchangeTerminalAndUsage`: stream with `response.completed` `{"response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`; assert `Terminal=="response.completed"`, `Finish=="completed"`, `UsageIssues` empty; a mock missing usage yields `["usage missing"]`.
- `TestResponseFailedExchange`: failed event with `error` object; `BasicCase.Run` verdict FAIL, `Exchanges[0].Error` contains the code.
- `TestTransportErrorInconclusive` and `TestSendRawAuthModes` for responses (same shape as chat: invalid/missing `Authorization`).
- `TestStreamIncompleteOnReadError`: hijacked HTTP 200 stream cut mid-event -> `Incomplete == true` -> basic case INCONCLUSIVE.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/responses/ -run 'TestInputItemListMarshals|TestStreamToolCallCallIDAndOutputItems|TestExchangeTerminalAndUsage|TestResponseFailedExchange|TestTransportErrorInconclusive|TestSendRawAuthModes|TestStreamIncompleteOnReadError'`
Expected: compile errors / failures.

- [ ] **Step 3: Implement client/stream/case changes**

Same Exchange-fill pattern as chat; `openai.Client.DoAuth`/`PostJSONRaw` from Task 2 provide auth modes. Use `httpx.JSONMember` for `usage`/`output`/`error`/`item`. Update the seven existing cases to attach exchanges.

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(responses): capture exchange evidence, auth modes and replay items"
```

---

### Task 5: Messages client exchange evidence, auth/raw send, block replay, usage merge

**Files:**
- Modify: `internal/messages/client.go`, `internal/messages/stream.go`
- Modify: `internal/messages/basic.go`, `system.go`, `thinking.go`, `cache_control.go`, `tool_use.go`
- Test: `internal/messages/cases_test.go`

**Interfaces:**
- Produces:
```go
// Message
Content any // json:"content,omitempty" — string or content-block list (was string)
// Request
ToolChoice json.RawMessage // json:"tool_choice,omitempty"
// ToolCall gains
ID string
// Response gains
StopReason string // json:"stop_reason"
// Result gains
Finish   string
Blocks   []json.RawMessage // assistant content blocks in wire shape for replay
Exchange registry.Exchange
// Client gains
func (c *Client) SendRaw(ctx context.Context, body []byte, auth registry.AuthMode) (*Result, error)
```
- `doAuth(ctx, body, auth)`: `AuthDefault` -> `x-api-key: <apiKey>`; `AuthInvalid` -> `x-api-key: <InvalidCredential>`; `AuthMissing` -> omit `x-api-key`; `anthropic-version` stays.
- Non-stream: `Blocks` = raw `content` array elements; `StopReason` -> `Finish`; `Terminal = Finish when non-empty`; `ToolCalls` carry `ID`; usage issues require integer `input_tokens`, `output_tokens` >= 0, optional cache fields >= 0 when present.
- Stream:
  - usage merges `message_start.message.usage` with `message_delta.usage` (JSON object merge, later keys overwrite; typed `Usage` keeps `InputTokens` from message_start when later event omits it, `OutputTokens` from the latest non-zero);
  - `content_block_start`/`content_block_delta`/`content_block_stop` accumulate blocks: text_delta -> text, thinking_delta -> thinking, signature_delta -> signature, input_json_delta -> partial JSON; on stop emit raw block (`text`, `thinking` with signature, `tool_use` with id/name/input) into `Blocks`; for `tool_use` prefer accumulated `input_json_delta` over the start block's `input:{}`; append to `ToolCalls` with `ID`;
  - `message_delta.delta.stop_reason` -> `Finish`; `message_stop` -> `Terminal = "message_stop"`; `type:"error"` event -> `Exchange.Error`, return error whose text includes the upstream message.
  - `streamEvent.ContentBlock` needs `Thinking`, `Signature` fields; `Delta` needs `Thinking`, `Signature`, `StopReason`; add `Error json.RawMessage`.
- Existing messages cases attach exchanges; retry-on-temperature appends both.

- [ ] **Step 1: Write failing tests in `internal/messages/cases_test.go`**
- `TestStreamToolUseFragments`: stream with `content_block_start` tool_use `{id:"tu1",name:"get_weather",input:{}}`, `content_block_delta` `input_json_delta` `"{\"location\":\"Shanghai\"}"`, `content_block_stop`; assert `ToolCalls[0].ID=="tu1"`, `Name=="get_weather"`, `Input` decodes location Shanghai; `Blocks` has one `tool_use` block with id/name/input.
- `TestStreamThinkingPreserved`: blocks thinking `{thinking:"hm"}` + `signature_delta` `"sig1"` then tool_use; assert the thinking raw block in `Blocks` contains `"signature":"sig1"` and appears before the tool_use block.
- `TestStreamUsageMerge`: `message_start` usage `{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":4}` then `message_delta` `{"usage":{"output_tokens":5}}`; assert `Usage.InputTokens==10`, `Usage.OutputTokens==5`, `Usage.CacheReadInputTokens==4`, `Exchange.Usage` raw contains `"input_tokens":10` and `"output_tokens":5`, `UsageIssues` empty.
- `TestExchangeTerminalAndUsagePlain`: plain response with `stop_reason:"end_turn"` and usage; assert `Finish=="end_turn"`, `Terminal=="end_turn"`, no usage issues; missing `output_tokens` gives an issue mentioning `output_tokens`.
- `TestTransportErrorInconclusive`, `TestSendRawAuthModes` (x-api-key modes), `TestStreamIncompleteOnReadError` (hijacked 200 stream).
- `TestStreamErrorEvent`: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` -> case FAIL detail contains `Overloaded`, `Exchange.Error` contains `overloaded_error`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/messages/ -run 'TestStreamToolUseFragments|TestStreamThinkingPreserved|TestStreamUsageMerge|TestExchangeTerminalAndUsagePlain|TestTransportErrorInconclusive|TestSendRawAuthModes|TestStreamIncompleteOnReadError|TestStreamErrorEvent'`
Expected: compile errors / failures.

- [ ] **Step 3: Implement client/stream/case changes**

Implement `Blocks` accumulation and the helpers above; existing `Message.Content` string uses in tests still compare with interface equality. Update the five existing cases to attach exchanges.

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(messages): capture exchange evidence, auth modes, block replay and usage merge"
```

---

### Task 6: Negative and error-contract cases

**Files:**
- Create: `internal/chat/negative.go`, `internal/responses/negative.go`, `internal/messages/negative.go`
- Modify: `internal/chat/cases.go`, `internal/responses/cases.go`, `internal/messages/cases.go`
- Modify: `internal/cmd/cmd_test.go` (`apiMockHandler` auth + validation handling)
- Test: `internal/chat/cases_test.go`, `internal/responses/cases_test.go`, `internal/messages/cases_test.go`, `internal/cmd/cmd_test.go`

**Interfaces:**
- Each format adds `type negativeCase struct { client *Client; id, name, desc string; body func(model string) map[string]any; auth registry.AuthMode }` implementing `CompatCase` (`Intent()` returns `IntentNegative`) and `func negativeCases(client *Client) []registry.CompatCase`.
- `Run`: marshal `body(model)` -> `client.SendRaw(ctx, body, auth)` -> return `cases.JudgeRejection(res.Exchange)`; if `res == nil` return `cases.Fail("request failed: %v", err)`.
- Case IDs and bodies:
  - chat: `chat:auth-invalid` (base body, `AuthInvalid`), `chat:auth-missing` (base body, `AuthMissing`), `chat:missing-model` (delete `model`), `chat:missing-required` (delete `messages`), `chat:invalid-param` (set `max_completion_tokens: -1`). Base body: `{"model": model, "messages":[{"role":"user","content":"Reply with exactly the word: pong"}], "max_completion_tokens": 16}`.
  - responses: `responses:auth-invalid`, `responses:auth-missing`, `responses:missing-model` (delete `model`), `responses:missing-required` (delete `input`), `responses:invalid-param` (`max_output_tokens: -1`). Base body: `{"model": model, "input":"Reply with exactly the word: pong", "max_output_tokens": 16}`.
  - messages: `messages:auth-invalid`, `messages:auth-missing`, `messages:missing-model` (delete `model`), `messages:missing-required` (delete `messages`), `messages:invalid-param` (`max_tokens: -1`). Base body: `{"model": model, "max_tokens": 16, "messages":[{"role":"user","content":"Reply with exactly the word: pong"}]}`.
- `Format().Cases` appends `negativeCases(client)...` after the positive cases (final order adds `stream-usage` before them in Task 8).
- `apiMockHandler` in `cmd_test.go`: before decoding the typed request, enforce auth (`Authorization: Bearer test-key` for chat/responses; `x-api-key: test-key` for messages — missing/other values -> 401 `{"error":{"message":"invalid api key","type":"authentication_error","code":"invalid_api_key"}}`); then validation: missing/empty `model`, missing `messages`/`input`, or negative output budget (`max_completion_tokens`/`max_output_tokens`/`max_tokens` < 0) -> 400 `{"error":{"message":"invalid request","type":"invalid_request_error","param":"..."}}`.

- [ ] **Step 1: Write failing tests**
- Per format, table test over the five cases with a local mock server:
  - expected rejection: respond 401/400 with `{"error":{"type":"invalid_request_error"}}` -> `Verdict == PASS`, detail contains `rejected as expected`; assert request shape per case (e.g. chat `missing-model`: raw body has no `model` key — decode into `map[string]any` and check absence; `invalid-param`: `max_completion_tokens == -1`; `auth-missing`: `Authorization` header empty; `auth-invalid`: header equals `Bearer invalid-test-credential`).
  - accepted (200 with valid body) -> `Verdict == FAIL`, detail contains `expected rejection`.
  - 500 -> `Verdict == FAIL`.
  - 400 with HTML body -> `Verdict == FAIL`, detail contains `without error object`.
  - transport error (closed server) -> `Verdict == INCONCLUSIVE`.
  - assert `Intent() == registry.IntentNegative`.
- `internal/cmd/cmd_test.go`: run `compatibility` against updated `apiMockHandler`; assert all new negative IDs appear PASS (update `allCaseIDs` only in Task 9 if preferred, but the mock must accept these requests now).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/chat ./internal/responses ./internal/messages ./internal/cmd`
Expected: compile errors / failures.

- [ ] **Step 3: Implement the negative cases and mock updates**

Use `cases.JudgeRejection`, `cases.PassEx`/`FailEx`, `cases.InvalidCredential`. Update `TestFormat` expected ID lists in the three format test files to include the new negative IDs.

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(compat): add negative and error-contract cases for all three formats"
```

---

### Task 7: Tool closure round trips

**Files:**
- Modify: `internal/chat/tool_call.go`, `internal/responses/tool_call.go`, `internal/messages/tool_use.go`
- Modify: `internal/cmd/cmd_test.go` (`apiMockHandler` tool payloads + closure responses)
- Test: format `cases_test.go` tool tests + `cmd_test.go`

**Interfaces:**
- Consumes: `cases.ToolClosurePrompt`, `cases.ToolReceipt`, `cases.CheckToolArgs`, `cases.PassEx`/`FailEx`; chat `Message.{ToolCalls,ToolCallID,ReasoningContent}`, `Request.ToolChoice`, `Result.{Content,ReasoningContent,ToolCalls}`; responses `Request.{Input any,ToolChoice}`, `Result.{OutputItems,ToolCalls,Content}`, `ToolCall.CallID`; messages `Message.Content any`, `Request.ToolChoice`, `Result.{Blocks,ToolCalls,Content}`, `ToolCall.ID`.
- Behavior (all three):
  1. First request: prompt `cases.ToolClosurePrompt`, same `get_weather` tool schema (`location` required). Assert exactly one tool call, name `get_weather`, non-empty call ID (`id` / `call_id` / `ID`), `cases.CheckToolArgs(...)` nil. On failure return `FailEx(exchanges, detail)` without sending the second request.
  2. Closure request with `tool_choice` none (`"none"` for chat/responses; `{"type":"none"}` for messages), same model/tools:
     - chat messages: `[user prompt, assistant{Role:"assistant", Content: res1.Content, ReasoningContent: res1.ReasoningContent, ToolCalls: res1.ToolCalls}, tool{Role:"tool", ToolCallID: call.ID, Content: cases.ToolReceipt}]`.
     - responses input: item array `[{"role":"user","content": ToolClosurePrompt}, ...res1.OutputItems, {"type":"function_call_output","call_id": call.CallID, "output": cases.ToolReceipt}]`.
     - messages messages: `[user prompt, {"role":"assistant","content": res1.Blocks}, {"role":"user","content":[{"type":"tool_result","tool_use_id": call.ID,"content": cases.ToolReceipt}]}]`.
     Pass the item arrays/content as `[]json.RawMessage` (marshal via `cases.MustJSON`) so the wire shape is exact.
  3. Second response: trimmed `Content == cases.ToolReceipt` -> `PassEx([]Exchange{ex1, ex2}, "tool call arguments match; closure returned receipt")`; wrong text or request error -> `FailEx` naming `closure: ...`.
- No temperature override in tool cases.

- [ ] **Step 1: Write failing tests**
- Chat (stream + plain): first mock returns tool call with fragmented arguments (`{"loc` + `ation":"Shanghai"}`) and `id:"c1"`; second request asserts `messages[1].role=="assistant"` with `tool_calls[0].id=="c1"`, `messages[2].role=="tool"`, `tool_call_id=="c1"`, `content=="RCPT_91"`, `tool_choice=="none"`; responds `RCPT_91`. Assert `PASS`, `len(Exchanges)==2`. Also `TestChatToolClosureReplaysReasoning`: stream includes `reasoning_content:"think"` in the tool call delta; assert the closure assistant message carries `reasoning_content:"think"`.
- Responses: first mock returns output item with `call_id:"call_9"`, `arguments:"{\"location\":\"Shanghai\"}"`; closure request input (decode raw body into `map[string]any`) contains the original user item, the raw function_call item with `call_id`, and `{"type":"function_call_output","call_id":"call_9","output":"RCPT_91"}`; `tool_choice=="none"`; second returns text `RCPT_91`.
- Messages: mock streams tool_use `id:"tu1"` with `input_json_delta` `{"location":"Shanghai"}`, then closure asserts assistant content includes the tool_use block and a thinking block with signature when present, user content has `tool_result` with `tool_use_id:"tu1"` and `content:"RCPT_91"`, `tool_choice == {"type":"none"}`; second returns `RCPT_91` text.
- Failure paths: wrong name, wrong args (`location:"Beijing"`), missing call ID, wrong closure text — assert `FAIL` and (for phase-1 failures) no second request was sent.
- `cmd_test.go` mock: update tool payloads to return `get_weather` args `{"location":"Shanghai"}` and call IDs (`c1`/`call_1`/`tu1`); old string arguments `{}` become invalid. Add closure-response detection (chat: message with `role=="tool"`; responses: input array containing `function_call_output`; messages: message content array containing `tool_result`) returning text `RCPT_91`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/chat ./internal/responses ./internal/messages ./internal/cmd`
Expected: failures on tool tests.

- [ ] **Step 3: Implement the three tool cases and mock updates**

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(compat): turn tool-call cases into full closure round trips"
```

---

### Task 8: `stream-usage` cases

**Files:**
- Create: `internal/chat/stream_usage.go`, `internal/responses/stream_usage.go`, `internal/messages/stream_usage.go`
- Modify: `Format().Cases` in `internal/chat/cases.go`, `internal/responses/cases.go`, `internal/messages/cases.go` (insert `stream-usage` after the tool case, before the negative cases)
- Test: format `cases_test.go` (or new `stream_usage_test.go` per format), `internal/cmd/cmd_test.go`

**Interfaces:**
- Each format adds `StreamUsageCase` with ID `<format>:stream-usage`, name `stream-usage`, intent positive.
- Request: tiny prompt `"Reply with exactly the word: pong"` (messages `MaxTokens: 1024`; chat relies on automatic `include_usage` when streamed; no special fields otherwise).
- Run: `res, err := client.Send(ctx, req)`; on error `FailEx([]Exchange{ex}, "request failed: %v", err)`.
  - `ex.Terminal == ""` -> `FailEx(..., "response has no completion marker")` (covers both modes: streamed marker or non-stream finish).
  - `len(ex.UsageIssues) > 0` -> `FailEx(..., "usage issues: %s", strings.Join(ex.UsageIssues, "; "))`.
  - else `PassEx([]Exchange{ex}, "completion marker "+ex.Terminal+" observed; usage consistent")`.

- [ ] **Step 1: Write failing tests**
- Per format: pass path streaming; pass path `--no-stream` (client constructed with `stream=false`; mock returns `finish_reason`/`status`/`stop_reason` + usage); clean EOF stream without marker (chat: no `[DONE]`/no finish_reason; responses: no `response.completed`; messages: no `message_stop`) -> `FAIL` detail `no completion marker`; missing usage -> `FAIL` detail contains `usage missing`; chat sum mismatch (`prompt_tokens:10,completion_tokens:5,total_tokens:99`) -> `FAIL` detail contains `total_tokens`; messages `message_start` input + output-only `message_delta` -> `PASS` (merge); chat usage-only final chunk after content chunks -> `PASS` (merge/extract).
- `cmd_test.go`: assert all three `stream-usage` cases appear PASS with the mock (chat mock usage chunk + `[DONE]`; responses `response.completed` with usage; messages `message_stop`; add `message_start` to the messages mock if needed).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/chat ./internal/responses ./internal/messages ./internal/cmd`
Expected: compile errors / failures.

- [ ] **Step 3: Implement the three cases and register them in `Format().Cases`**

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "feat(compat): add stream terminal and usage consistency case per format"
```

---

### Task 9: CLI integration tests, JSON contract assertions and docs

**Files:**
- Modify: `internal/cmd/cmd_test.go` (`allCaseIDs`, JSON report assertions, exit-code/gating tests)
- Modify: `README.md`, `docs/design.md`, `.claude/skills/llm-api-test/SKILL.md`
- Optional: `.claude/skills/llm-api-test/assets/compat-template.html` (U legend wording only, no restyling)

**Interfaces:**
- Final `allCaseIDs` order per format as in Global Constraints (35 total).
- `TestCompatOutJSON` additionally asserts: every case has `Intent` and `Verdict`; `Support == (Verdict == "PASS")`; at least one case has non-empty `Evidence` with `HTTPStatus != 0`, `TimingMS.TotalMS > 0`, `Request` present; the three tool cases have `len(Evidence) == 2`; negative cases have `Intent == "negative"`.
- Exit-code/gating test: all pass -> exit 0; server failing all requests -> chat:basic `FAIL`, rest `NOT_RUN` with detail `skipped: basic failed`, exit 1; transport-closed server -> basic `INCONCLUSIVE`, rest `NOT_RUN`, exit 1.

- [ ] **Step 1: Update the failing tests in `internal/cmd/cmd_test.go`**

Update `allCaseIDs` to the 35 IDs. Add assertions listed above; update `TestCompatibilityFailure` to check `NOT_RUN` + `skipped: basic failed` (the `NOT_RUN` text replaces `FAIL` on skipped lines — assert both `lineHas(out, "chat:basic", "FAIL")` and `lineHas(out, "chat:seed", "NOT_RUN")`).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/cmd/`
Expected: failures until mock is complete (already updated in Tasks 6–8) and expectations align.

- [ ] **Step 3: Fix mock or expectations; update docs**
- `README.md`: compatibility case table now 35 cases (chat 11, responses 13, messages 11) including the new case names; document verdicts/intents/evidence in the JSON report section; exit-code note ("0 all PASS, 1 any non-PASS").
- `docs/design.md`: test organization lists the new cases, verdict model, intent, basic gating `NOT_RUN`, strict exit code.
- `.claude/skills/llm-api-test/SKILL.md`: `17 cases` -> `35 cases`, mention verdicts/intents and evidence in `-o` JSON; if the template U legend wording is touched, change "did not complete (timeout/transport)" to also mention inconclusive probes (no CSS/markup changes).

- [ ] **Step 4: Run `make verify && make test`**

Expected: PASS, 0 lint issues.

- [ ] **Step 5: Commit**

```bash
git add -A
git commit -m "test(compat): cover verdict/evidence JSON contract and document new compatibility surface"
```

---

## Self-Review Notes

- Spec §1 (verdict/intent) -> Task 1. §2 (exchange evidence) -> Tasks 1–5. §3 (negative cases) -> Tasks 2, 6. §4 (tool closure) -> Tasks 3–5 (replay data), 7. §5 (stream-usage) -> Task 8. §6 (JSON report) -> Tasks 1, 9. §7 (docs/tests) -> Task 9 plus per-task tests.
- `registry.InvalidCredential` and `registry.AuthMode` live in `internal/registry/exchange.go` (Task 1); openai, messages and negative cases reference the single constant.
- `FailRaw` remains for cases without a client result; new/updated network cases use `PassEx`/`FailEx`.
- Messages `Message.Content` type change to `any` keeps existing string literals and test comparisons compiling.
