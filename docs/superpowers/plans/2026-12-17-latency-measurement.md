# Latency measurement scenarios + failure-aware stats Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a deterministic three-scenario latency suite with answer assertions, failure-aware benchmark statistics, and measurement controls to `llm-api-test`.

**Architecture:** A `cases` scenario package defines prompts + answer checks; the runner passes a `BenchmarkPrompt` (text + optional check) per request and evaluates the check from `Metrics.Content`; `aggregate` keeps timing observations from failed samples and computes valid/slow/assertion counts; the `latency` command gains `--scenario`, both benchmark commands gain `--fresh-connection`; chat's stream timing becomes content-only to match responses/messages.

**Tech Stack:** Go 1.26, cobra, `net/http/httptest` mocks, existing `internal/registry` / `internal/runner` / `internal/cmd` structure.

**Spec:** `docs/superpowers/specs/2026-12-17-latency-measurement-design.md`

## Global Constraints

- Code comments and commit messages must be in English.
- Run `make verify` and `make test` before every code commit.
- Existing `latency`/`throughput` default behavior stays unchanged except the additive report lines (`Valid:`/`Slow:`/`Assertion:`), the content-only chat TTFT definition, and the timeout scaling.
- JSON report changes are additive only; existing field names and meanings stay.
- Scenario prompts are self-written; do not copy the reference package's prompt strings.
- Do not add new dependencies (stdlib + cobra + yaml.v3 only).

## Review Focus

For each item below the owning task has a test that pins the behavior:

1. **Multi-run wave timeout / report order** — `latency --scenario all --api-format all` with multiple models must not time out partway and must emit one report per (format, model, scenario) in format → model → scenario order. Pinned by `TestBenchmarkTimeoutScales` and `TestLatencyScenarioAllFormats` (Task 5).
2. **Mid-stream failure after first content** — the failed request keeps its observed TTFB/TTFT/Total in the summaries and valid counts, counts as assertion checked-but-not-passed, and fails the command. Pinned by `TestAggregateKeepsFailedTimings`, `TestBenchmarkPreservesPartialMetricsOnStreamError` (Tasks 3–4) and `TestLatencyScenarioAssertionFailure` (Task 5).
3. **Reasoning-only streams** — chat reasoning deltas must not set TTFT/TPOTs/Chunks/ContentBytes while `ReasoningContent` and `ReasoningTokens` stay populated. Pinned by `TestBenchmarkReasoningContent` / `TestBenchmarkReasoningOnlyNoTTFT` (Task 1).
4. **Providers/models that reject reasoning fields** — scenario requests add no `reasoning_effort` / `thinking` field unless `--reasoning-effort` is passed; messages only maps `none` to `thinking: {"type":"disabled"}`. Pinned by `TestBenchmarkReasoningEffortNoneDisablesThinking` (Task 6) and existing chat/responses reasoning tests.
5. **Fresh connection vs keep-alive** — `--fresh-connection` opens one connection per request while the default reuses a keep-alive connection, and the report records `fresh_connection: true`. Pinned by `TestFreshConnectionFlag` (Task 6).

---

### Task 1: Content-only TTFT in the chat stream

**Files:**
- Modify: `internal/chat/stream.go:168-185`
- Modify: `internal/chat/cases_test.go` (`TestBenchmarkReasoningContent`, new `TestBenchmarkReasoningOnlyNoTTFT`)

**Interfaces:**
- Consumes: existing chat SSE stream parsing.
- Produces: chat TTFT/TPOTs/Chunks/ContentBytes driven only by `delta.Content`; `res.ReasoningContent` accumulation and `Metrics.ReasoningTokens` unchanged.

- [ ] **Step 1: Update and add the failing tests**

Replace `TestBenchmarkReasoningContent` in `internal/chat/cases_test.go` and add `TestBenchmarkReasoningOnlyNoTTFT`:

```go
// TestBenchmarkReasoningContent covers reasoning models: `reasoning_content`
// deltas are still captured but do not count toward TTFT, chunk intervals, or
// content bytes; those measure visible answer deltas, matching the responses
// and messages benchmarks.
func TestBenchmarkReasoningContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"reasoning_content":"The"}}]}`,
			`{"choices":[{"delta":{"reasoning_content":" user"}}]}`,
			`{"choices":[{"delta":{"content":"Hello"}}]}`,
			`{"usage":{"prompt_tokens":10,"completion_tokens":3,"completion_tokens_details":{"reasoning_tokens":2}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
	if m.TTFT <= 0 {
		t.Error("TTFT not recorded for the first content delta")
	}
	if len(m.TPOTs) != 0 {
		t.Errorf("TPOTs = %d gaps, want 0 (one content delta)", len(m.TPOTs))
	}
	if m.Chunks != 1 || m.ContentBytes != 5 {
		t.Errorf("Chunks/ContentBytes = %d/%d, want 1/5", m.Chunks, m.ContentBytes)
	}
	if m.ReasoningTokens != 2 {
		t.Errorf("ReasoningTokens = %d, want 2", m.ReasoningTokens)
	}
}

func TestBenchmarkReasoningOnlyNoTTFT(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"reasoning_content":"The"}}]}`,
			`{"choices":[{"delta":{"reasoning_content":" user"}}]}`,
			`{"usage":{"prompt_tokens":10,"completion_tokens":2,"completion_tokens_details":{"reasoning_tokens":2}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
	if m.TTFT != 0 || m.Chunks != 0 || m.ContentBytes != 0 {
		t.Errorf("reasoning-only stream: TTFT=%v Chunks=%d ContentBytes=%d, want 0/0/0",
			m.TTFT, m.Chunks, m.ContentBytes)
	}
	if m.ReasoningTokens != 2 {
		t.Errorf("ReasoningTokens = %d, want 2", m.ReasoningTokens)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/chat -run 'TestBenchmarkReasoning'`
Expected: FAIL — `TestBenchmarkReasoningContent` reports TPOTs=2/Chunks=3; `TestBenchmarkReasoningOnlyNoTTFT` reports non-zero TTFT/Chunks.

- [ ] **Step 3: Implement content-only timing in `internal/chat/stream.go`**

Replace the block from `delta := choice.Delta` through the closing brace of the
`if delta.Content != "" || delta.ReasoningContent != ""` timing block (just before
`for _, frag := range delta.ToolCalls`) with:

```go
			delta := choice.Delta
			if delta.ReasoningContent != "" {
				reasoning.WriteString(delta.ReasoningContent)
			}
			if delta.Content != "" {
				now := time.Now()
				if res.Metrics.TTFT == 0 {
					res.Metrics.TTFT = now.Sub(start)
				}
				if !prevChunk.IsZero() {
					res.Metrics.TPOTs = append(res.Metrics.TPOTs, now.Sub(prevChunk))
				}
				prevChunk = now
				content.WriteString(delta.Content)
				res.Metrics.Chunks++
				res.Metrics.ContentBytes += len(delta.Content)
			}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/chat -run 'TestBenchmarkReasoning|TestStreamReasoningCaptured'`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/chat/stream.go internal/chat/cases_test.go
git commit -m "fix(chat): measure TTFT from content deltas only" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 2: Latency scenario definitions

**Files:**
- Create: `internal/cases/scenarios.go`
- Test: `internal/cases/scenarios_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `type Scenario struct { Name string; Prompt func(n int) string; Check func(n int, content string) bool }`
  - `func Scenarios() []Scenario` — order `short`, `long-input`, `long-output`
  - `func ScenarioByName(name string) (Scenario, bool)`

- [ ] **Step 1: Write the failing tests**

Create `internal/cases/scenarios_test.go`:

```go
package cases

import (
	"encoding/json"
	"strings"
	"testing"
)

func rangeInts() []int {
	out := make([]int, 100)
	for i := range out {
		out[i] = i + 1
	}
	return out
}

func TestScenariosOrderAndLookup(t *testing.T) {
	scens := Scenarios()
	if len(scens) != 3 {
		t.Fatalf("Scenarios() = %d, want 3", len(scens))
	}
	for i, name := range []string{"short", "long-input", "long-output"} {
		if scens[i].Name != name {
			t.Errorf("Scenarios()[%d].Name = %q, want %q", i, scens[i].Name, name)
		}
	}
	for _, name := range []string{"short", "long-input", "long-output"} {
		sc, ok := ScenarioByName(name)
		if !ok || sc.Name != name {
			t.Errorf("ScenarioByName(%q) = %q, %v; want found", name, sc.Name, ok)
		}
	}
	if _, ok := ScenarioByName("nope"); ok {
		t.Error("ScenarioByName(nope) = found, want false")
	}
}

func TestScenarioShortPromptsAndChecks(t *testing.T) {
	short, _ := ScenarioByName("short")
	p0, p1 := short.Prompt(0), short.Prompt(1)
	if p0 == p1 {
		t.Error("short prompts for n=0 and n=1 must differ")
	}
	if !strings.Contains(p0, "31 plus 17") {
		t.Errorf("short prompt(0) = %q, want operands 31 plus 17", p0)
	}
	if !strings.Contains(p1, "32 plus 18") {
		t.Errorf("short prompt(1) = %q, want operands 32 plus 18", p1)
	}
	if !short.Check(0, "48") || !short.Check(0, "  48\n") {
		t.Error("short.Check must accept the exact trimmed answer 48")
	}
	if short.Check(0, "49") || short.Check(1, "48") {
		t.Error("short.Check must reject a wrong or stale answer")
	}
}

func TestScenarioLongInputPromptAndCheck(t *testing.T) {
	longInput, _ := ScenarioByName("long-input")
	p := longInput.Prompt(0)
	lines := strings.Split(p, "\n")
	if len(lines) != 181 {
		t.Fatalf("long-input prompt has %d lines, want 181", len(lines))
	}
	if !strings.HasPrefix(lines[0], "reference_000:") || !strings.HasPrefix(lines[179], "reference_179:") {
		t.Errorf("reference lines malformed: first=%q last=%q", lines[0], lines[179])
	}
	if !strings.HasSuffix(p, scenarioShortPrompt(0)) {
		t.Errorf("long-input prompt does not end with the short task")
	}
	if !longInput.Check(0, "48") || longInput.Check(0, "47") {
		t.Error("long-input check must apply the integer answer")
	}
}

func TestScenarioLongOutputPromptAndCheck(t *testing.T) {
	longOutput, _ := ScenarioByName("long-output")
	p := longOutput.Prompt(0)
	if !strings.Contains(p, "JSON array") || !strings.Contains(p, "1 through 100") {
		t.Errorf("long-output prompt = %q", p)
	}
	if longOutput.Prompt(0) == longOutput.Prompt(1) {
		t.Error("long-output prompts for n=0 and n=1 must differ")
	}
	want, err := json.Marshal(rangeInts())
	if err != nil {
		t.Fatal(err)
	}
	if !longOutput.Check(0, string(want)) {
		t.Error("long-output.Check must accept a compact JSON array 1..100")
	}
	spaced := strings.ReplaceAll(string(want), ",", ", ")
	if !longOutput.Check(0, " "+spaced+"\n") {
		t.Error("long-output.Check must accept whitespace variants")
	}
	if longOutput.Check(0, "```json\n"+string(want)+"\n```") {
		t.Error("long-output.Check must reject markdown-fenced output")
	}
	if longOutput.Check(0, "[1,2,3]") {
		t.Error("long-output.Check must reject a truncated range")
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/cases -run TestScenario`
Expected: FAIL (build error: `Scenarios`, `ScenarioByName`, `scenarioShortPrompt` undefined).

- [ ] **Step 3: Implement `internal/cases/scenarios.go`**

```go
package cases

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Scenario is one fixed latency workload with a deterministic answer. n is
// the 0-based sample index: successive requests carry distinct task text so
// they cannot hit each other's prompt cache.
type Scenario struct {
	Name   string
	Prompt func(n int) string
	Check  func(n int, content string) bool
}

// Scenarios returns the latency scenarios in report order.
func Scenarios() []Scenario {
	return []Scenario{
		{Name: "short", Prompt: scenarioShortPrompt, Check: checkIntegerAnswer},
		{Name: "long-input", Prompt: scenarioLongInputPrompt, Check: checkIntegerAnswer},
		{Name: "long-output", Prompt: scenarioLongOutputPrompt, Check: checkRangeAnswer},
	}
}

// ScenarioByName returns the named scenario.
func ScenarioByName(name string) (Scenario, bool) {
	for _, sc := range Scenarios() {
		if sc.Name == name {
			return sc, true
		}
	}
	return Scenario{}, false
}

const longInputLines = 180

func scenarioShortPrompt(n int) string {
	return fmt.Sprintf("Latency sample %02d. Compute %d plus %d and reply with only the integer.", n, 31+n, 17+n)
}

func scenarioLongInputPrompt(n int) string {
	var b strings.Builder
	for i := 0; i < longInputLines; i++ {
		fmt.Fprintf(&b, "reference_%03d: immutable material code %d.\n", i, i*31%997)
	}
	b.WriteString(scenarioShortPrompt(n))
	return b.String()
}

func scenarioLongOutputPrompt(n int) string {
	return fmt.Sprintf("Latency sample %02d. Reply with a JSON array of every integer from 1 through 100 in order, using no markdown or other text.", n)
}

func checkIntegerAnswer(n int, content string) bool {
	return strings.TrimSpace(content) == strconv.Itoa(48+2*n)
}

func checkRangeAnswer(_ int, content string) bool {
	var got []int
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &got); err != nil {
		return false
	}
	if len(got) != 100 {
		return false
	}
	for i, v := range got {
		if v != i+1 {
			return false
		}
	}
	return true
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/cases -run TestScenario`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/cases/scenarios.go internal/cases/scenarios_test.go
git commit -m "feat(cases): add latency scenario prompts and answer checks" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 3: Benchmark prompt checks, Metrics content/start, partial metrics

**Files:**
- Modify: `internal/registry/registry.go` (`BenchmarkPrompt`, `Metrics` fields)
- Modify: `internal/runner/benchmark.go` (`promptOf` type, `runBenchmarkRequest`)
- Modify: `internal/runner/rate.go` (`promptOf` type, use `runBenchmarkRequest`)
- Modify: `internal/chat/benchmark.go`, `internal/responses/benchmark.go`, `internal/messages/benchmark.go`
- Modify tests: `internal/runner/benchmark_test.go`, `internal/runner/rate_test.go`, `internal/chat/cases_test.go`, `internal/responses/cases_test.go`, `internal/messages/cases_test.go`

**Interfaces:**
- Consumes: existing `BenchmarkCase`, `Metrics`, `RunBenchmark`, `RunRate`.
- Produces:
  - `registry.BenchmarkPrompt{Text string; Check func(content string) bool}`
  - `registry.Metrics` fields `Content string`, `Started time.Time`, `Asserted bool`, `AssertOK bool`
  - `RunBenchmark(..., promptOf func() registry.BenchmarkPrompt, ...)`
  - `RunRate(..., promptOf func() registry.BenchmarkPrompt, ...)`
  - `BenchmarkCase.Run(ctx, model, prompt string)` unchanged; format cases copy `res.Content` into `m.Content` on success and return partial `res.Metrics` with `Err` on error.

- [ ] **Step 1: Update runner tests and add the failing assertion test**

In `internal/runner/benchmark_test.go`:
- Change `staticPrompt` to:

```go
func staticPrompt(s string) func() registry.BenchmarkPrompt {
	return func() registry.BenchmarkPrompt { return registry.BenchmarkPrompt{Text: s} }
}
```

- In `TestRunBenchmarkPromptSourcePerRequest`, change the prompt source to:

```go
	promptOf := func() registry.BenchmarkPrompt {
		n++
		return registry.BenchmarkPrompt{Text: fmt.Sprintf("prompt-%d", n)}
	}
```

- Add:

```go
// answerCheckCase returns a fixed content (or error) for assertion tests.
type answerCheckCase struct {
	content string
	err     error
}

func (answerCheckCase) ID() string   { return "fake:answer" }
func (answerCheckCase) Desc() string { return "fake" }
func (c answerCheckCase) Run(ctx context.Context, model, prompt string) *registry.Metrics {
	m := &registry.Metrics{Total: 10 * time.Millisecond}
	if c.err != nil {
		m.Err = c.err
		return m
	}
	m.Content = c.content
	return m
}

func checkPrompt(check func(string) bool) func() registry.BenchmarkPrompt {
	return func() registry.BenchmarkPrompt {
		return registry.BenchmarkPrompt{Text: "p", Check: check}
	}
}

func TestRunBenchmarkEvaluatesAnswerCheck(t *testing.T) {
	match := func(content string) bool { return content == "48" }

	r := RunBenchmark(context.Background(), answerCheckCase{content: "48"}, "m", checkPrompt(match), 1, 1, nil)
	s := r.Samples[0]
	if s.Started.IsZero() {
		t.Error("Started not set on the sample")
	}
	if !s.Asserted || !s.AssertOK {
		t.Errorf("matching sample: Asserted/AssertOK = %v/%v, want true/true", s.Asserted, s.AssertOK)
	}
	if s.Content != "" {
		t.Errorf("Content = %q, want cleared after check", s.Content)
	}

	r = RunBenchmark(context.Background(), answerCheckCase{content: "49"}, "m", checkPrompt(match), 1, 1, nil)
	s = r.Samples[0]
	if !s.Asserted || s.AssertOK {
		t.Errorf("wrong-answer sample: Asserted/AssertOK = %v/%v, want true/false", s.Asserted, s.AssertOK)
	}

	r = RunBenchmark(context.Background(), answerCheckCase{content: "48", err: errBoom}, "m", checkPrompt(match), 1, 1, nil)
	s = r.Samples[0]
	if !s.Asserted || s.AssertOK {
		t.Errorf("failed sample: Asserted/AssertOK = %v/%v, want true/false", s.Asserted, s.AssertOK)
	}
}
```

In `internal/runner/rate_test.go`, update `TestRunRatePromptSourcePerRequest` prompt source the same way:

```go
	promptOf := func() registry.BenchmarkPrompt {
		n++
		return registry.BenchmarkPrompt{Text: fmt.Sprintf("prompt-%d", n)}
	}
```

In each format's `TestBenchmarkMetrics`, add a content assertion (`chatStream`/`respStream`/`msgStream` produce `"a"+"b"+"c"` → `"abc"`):

```go
	if m.Content != "abc" {
		t.Errorf("Content = %q, want abc", m.Content)
	}
```

Add a mid-stream failure test to each format's `cases_test.go`:

Chat (`internal/chat/cases_test.go`):

```go
// A request that fails mid-stream keeps the timings it already observed.
func TestBenchmarkPreservesPartialMetricsOnStreamError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer is not a hijacker")
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		body := "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n"
		io.WriteString(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: 9999\r\n\r\n"+body)
		buf.Flush()
		conn.Close()
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err == nil {
		t.Fatal("expected a stream error")
	}
	if m.TTFB <= 0 || m.TTFT <= 0 || m.Total <= 0 {
		t.Errorf("partial timings lost: TTFB=%v TTFT=%v Total=%v", m.TTFB, m.TTFT, m.Total)
	}
}
```

Responses (`internal/responses/cases_test.go`): same test with body
`data: {"type":"response.output_text.delta","delta":"Hi"}\n\n`.

Messages (`internal/messages/cases_test.go`): same test with body
`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}\n\n`.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/runner ./internal/chat ./internal/responses ./internal/messages`
Expected: FAIL/compile errors — `BenchmarkPrompt`, `Metrics.Content`, `Metrics.Started`, `Asserted`, `AssertOK` undefined; prompt sources have wrong type.

- [ ] **Step 3: Implement the registry, runner, and format changes**

In `internal/registry/registry.go`:

```go
// BenchmarkPrompt is one benchmark request's prompt plus an optional answer
// check. Check is nil for runs without assertions.
type BenchmarkPrompt struct {
	Text  string
	Check func(content string) bool
}
```

Add to `Metrics`:

```go
	// Content is the response text, used by the runner's answer check and
	// cleared before the sample is stored.
	Content string
	// Started is the request start time, filled by the benchmark runner.
	Started time.Time
	// Asserted reports whether an answer check was requested for this sample;
	// AssertOK reports whether the answer matched (meaningful only when
	// Asserted).
	Asserted bool
	AssertOK bool
```

In `internal/runner/benchmark.go`, add the shared helper:

```go
// runBenchmarkRequest invokes one benchmark request, records its start time,
// and evaluates the prompt's answer check when present. Content is cleared
// after evaluation so samples do not retain response text.
func runBenchmarkRequest(ctx context.Context, bc registry.BenchmarkCase, model string, p registry.BenchmarkPrompt) *registry.Metrics {
	start := time.Now()
	m := bc.Run(ctx, model, p.Text)
	if m.Started.IsZero() {
		m.Started = start
	}
	if p.Check != nil {
		m.Asserted = true
		m.AssertOK = m.Err == nil && p.Check(m.Content)
	}
	m.Content = ""
	return m
}
```

Change `RunBenchmark` and `runWaves` to take
`promptOf func() registry.BenchmarkPrompt` and call
`runBenchmarkRequest(ctx, bc, model, promptOf())` instead of `bc.Run(ctx, model, promptOf())`.
In `internal/runner/rate.go`, change `RunRate` to the same prompt source type and call
`runBenchmarkRequest`.

In each format's `benchmark.go`, replace the `res, err := ...` error handling with:

```go
	res, err := c.client.Send(ctx, req)
	if err != nil {
		if res == nil {
			return &registry.Metrics{Err: err}
		}
		m := res.Metrics
		m.Err = err
		return &m
	}
	m := res.Metrics
	m.Content = res.Content
	return &m
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/runner ./internal/chat ./internal/responses ./internal/messages`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/registry/registry.go internal/runner/benchmark.go internal/runner/rate.go internal/chat/benchmark.go internal/responses/benchmark.go internal/messages/benchmark.go internal/runner/benchmark_test.go internal/runner/rate_test.go internal/chat/cases_test.go internal/responses/cases_test.go internal/messages/cases_test.go
git commit -m "feat(runner): thread answer checks through benchmark prompts" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 4: Failure-aware statistics and report fields

**Files:**
- Modify: `internal/runner/metrics.go` (`aggregate`)
- Modify: `internal/runner/benchmark.go` (`BenchmarkReport` fields, `RunBenchmark`, `FormatBenchmarkReport`)
- Modify: `internal/runner/rate.go` (`RunRate` timestamps)
- Modify: `internal/runner/json.go` (`ValidJSON`, `SlowJSON`, `AssertionJSON`, report/request fields)
- Modify tests: `internal/runner/metrics_test.go`, `internal/runner/benchmark_test.go`, `internal/runner/json_test.go`

**Interfaces:**
- Consumes: `Metrics.{TTFB,TTFT,Total,Asserted,AssertOK,Started}` from Task 3.
- Produces:
  - `BenchmarkReport` fields: `Started, Finished time.Time`; `ValidTTFB, ValidTTFT, ValidTotal int`; `SlowTTFT5s, SlowTTFT10s, SlowTTFT20s int`; `AssertionChecked, AssertionPassed int`
  - JSON structs `ValidJSON{TTFB,TTFT,Total}`, `SlowJSON{GT5s,GT10s,GT20s}`, `AssertionJSON{Checked,Passed}`
  - `BenchmarkJSONReport` fields `StartedAt`, `FinishedAt`, `Valid`, `Slow`, `Assertion`
  - `RequestJSON` fields `StartedAt`, `AnswerOK`
  - text lines `Valid:`, `Slow:`, `Assertion:`

- [ ] **Step 1: Write the failing tests**

Add to `internal/runner/metrics_test.go`:

```go
// Failed samples keep the timings they already observed and stay visible in
// the valid counts; token/throughput aggregates remain success-only.
func TestAggregateKeepsFailedTimings(t *testing.T) {
	ms := []registry.Metrics{
		{TTFB: 10 * time.Millisecond, TTFT: 20 * time.Millisecond, Total: 100 * time.Millisecond,
			CompletionTokens: 5, PromptTokens: 10, ContentBytes: 3, Chunks: 2},
		{Err: errBoom, TTFB: 15 * time.Millisecond, TTFT: 30 * time.Millisecond, Total: 200 * time.Millisecond,
			CompletionTokens: 99, PromptTokens: 999, ContentBytes: 50, Chunks: 9, Asserted: true},
	}
	r := aggregate(ms)
	if r.TotalRequests != 2 || r.Failed != 1 {
		t.Errorf("TotalRequests/Failed = %d/%d, want 2/1", r.TotalRequests, r.Failed)
	}
	if r.ValidTTFB != 2 || r.ValidTTFT != 2 || r.ValidTotal != 2 {
		t.Errorf("valid counts = %d/%d/%d, want 2/2/2", r.ValidTTFB, r.ValidTTFT, r.ValidTotal)
	}
	if r.TTFB.P50 != 15*time.Millisecond || r.TTFB.Min != 10*time.Millisecond || r.TTFB.Max != 15*time.Millisecond {
		t.Errorf("TTFB summary = %+v, want min=10ms p50=15ms max=15ms", r.TTFB)
	}
	if r.TTFT.P50 != 30*time.Millisecond || r.TTFT.Min != 20*time.Millisecond || r.TTFT.Max != 30*time.Millisecond {
		t.Errorf("TTFT summary = %+v, want min=20ms p50=30ms max=30ms", r.TTFT)
	}
	if r.Total.P50 != 200*time.Millisecond || r.Total.Min != 100*time.Millisecond || r.Total.Max != 200*time.Millisecond {
		t.Errorf("Total summary = %+v, want min=100ms p50=200ms max=200ms", r.Total)
	}
	if r.AvgContentBytes != 3 || r.AvgChunks != 2 {
		t.Errorf("AvgContentBytes/AvgChunks = %d/%d, want 3/2 (success only)", r.AvgContentBytes, r.AvgChunks)
	}
	if r.Tokens.Completion.P50 != 5 || r.InputTokens != 10 {
		t.Errorf("token aggregates = completion %d input %d, want success-only 5/10", r.Tokens.Completion.P50, r.InputTokens)
	}
	if r.AssertionChecked != 1 || r.AssertionPassed != 0 {
		t.Errorf("assertion = %d/%d, want checked=1 passed=0", r.AssertionChecked, r.AssertionPassed)
	}
}

func TestAggregateSlowTTFT(t *testing.T) {
	ms := []registry.Metrics{
		{Total: time.Second, TTFT: 5 * time.Second},
		{Total: time.Second, TTFT: 5*time.Second + time.Millisecond},
		{Total: time.Second, TTFT: 10 * time.Second},
		{Total: time.Second, TTFT: 10*time.Second + time.Millisecond},
		{Total: time.Second, TTFT: 20 * time.Second, Err: errBoom},
		{Total: time.Second, TTFT: 20*time.Second + time.Millisecond},
	}
	r := aggregate(ms)
	if r.ValidTTFT != 6 {
		t.Errorf("ValidTTFT = %d, want 6 (failed sample included)", r.ValidTTFT)
	}
	if r.SlowTTFT5s != 5 || r.SlowTTFT10s != 3 || r.SlowTTFT20s != 1 {
		t.Errorf("slow counts 5/10/20 = %d/%d/%d, want 5/3/1", r.SlowTTFT5s, r.SlowTTFT10s, r.SlowTTFT20s)
	}
}

func TestAggregateAssertionCounts(t *testing.T) {
	ms := []registry.Metrics{
		{Asserted: true, AssertOK: true},
		{Asserted: true, AssertOK: false, Err: errBoom},
		{},
	}
	r := aggregate(ms)
	if r.AssertionChecked != 2 || r.AssertionPassed != 1 {
		t.Errorf("assertion checked/passed = %d/%d, want 2/1", r.AssertionChecked, r.AssertionPassed)
	}
}
```

Add to `internal/runner/benchmark_test.go`:

```go
func TestFormatBenchmarkReportValidSlowAssertion(t *testing.T) {
	r := BenchmarkReport{
		CaseID: "chat:benchmark", Mode: "latency", Stream: true, TotalRequests: 20,
		ValidTTFB: 19, ValidTTFT: 20, ValidTotal: 20,
		SlowTTFT5s: 1, SlowTTFT10s: 0, SlowTTFT20s: 0,
		AssertionChecked: 20, AssertionPassed: 19,
	}
	out := FormatBenchmarkReport(r)
	for _, want := range []string{
		"Valid: TTFB 19/20  TTFT 20/20  Total 20/20",
		"Slow: >5s 1/20 (all 20)  >10s 0/20 (all 20)  >20s 0/20 (all 20)",
		"Assertion: 19/20",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}

	plain := BenchmarkReport{CaseID: "chat:benchmark", Mode: "latency", Stream: false, TotalRequests: 4, ValidTotal: 4}
	out = FormatBenchmarkReport(plain)
	if !strings.Contains(out, "Valid: Total 4/4") {
		t.Errorf("non-stream report missing Valid line:\n%s", out)
	}
	if strings.Contains(out, "Slow:") || strings.Contains(out, "Assertion:") {
		t.Errorf("non-stream report must omit Slow/Assertion:\n%s", out)
	}
}
```

Add to `internal/runner/json_test.go`:

```go
func TestBenchmarkJSONFailureStats(t *testing.T) {
	started := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	finished := started.Add(30 * time.Second)
	rep := BenchmarkReport{
		Mode: "latency", Stream: true, TotalRequests: 2, Failed: 1,
		Started: started, Finished: finished,
		ValidTTFB: 2, ValidTTFT: 1, ValidTotal: 2,
		SlowTTFT5s: 1, SlowTTFT10s: 1, SlowTTFT20s: 1,
		AssertionChecked: 2, AssertionPassed: 1,
		Samples: []registry.Metrics{
			{Started: started.Add(time.Second), TTFT: 21 * time.Second, Asserted: true, AssertOK: true},
			{Started: started.Add(2 * time.Second), Err: errBoom, TTFB: 5 * time.Millisecond,
				Total: 11 * time.Millisecond, Asserted: true},
		},
	}
	j := rep.JSON("m", "http://x", "chat")
	if j.StartedAt != "2026-12-17T15:00:00Z" || j.FinishedAt != "2026-12-17T15:00:30Z" {
		t.Errorf("started/finished = %q/%q", j.StartedAt, j.FinishedAt)
	}
	if j.Valid == nil || j.Valid.TTFB != 2 || j.Valid.TTFT != 1 || j.Valid.Total != 2 {
		t.Errorf("Valid = %+v, want ttfb=2 ttft=1 total=2", j.Valid)
	}
	if j.Slow == nil || j.Slow.GT5s != 1 || j.Slow.GT10s != 1 || j.Slow.GT20s != 1 {
		t.Errorf("Slow = %+v, want gt_5s/10s/20s = 1/1/1", j.Slow)
	}
	if j.Assertion == nil || j.Assertion.Checked != 2 || j.Assertion.Passed != 1 {
		t.Errorf("Assertion = %+v, want checked=2 passed=1", j.Assertion)
	}
	if len(j.Requests) != 2 {
		t.Fatalf("Requests = %d, want 2", len(j.Requests))
	}
	r0, r1 := j.Requests[0], j.Requests[1]
	if r0.StartedAt != "2026-12-17T15:00:01Z" || r0.AnswerOK == nil || !*r0.AnswerOK {
		t.Errorf("request[0] started_at/answer_ok = %q/%v", r0.StartedAt, r0.AnswerOK)
	}
	if r1.StartedAt != "2026-12-17T15:00:02Z" || r1.AnswerOK == nil || *r1.AnswerOK {
		t.Errorf("request[1] started_at/answer_ok = %q/%v", r1.StartedAt, r1.AnswerOK)
	}
	if r1.TTFBMS != 5 || r1.TotalMS != 11 || r1.Error == "" {
		t.Errorf("failed request lost partial timings/error: %+v", r1)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/runner -run 'TestAggregate|TestFormatBenchmarkReportValidSlowAssertion|TestBenchmarkJSONFailureStats'`
Expected: FAIL/compile errors — new report/JSON fields undefined.

- [ ] **Step 3: Implement the aggregate, report, and JSON changes**

In `internal/runner/metrics.go`, change `aggregate` to collect timing observations and
assertion counts from every sample before the failure branch:

```go
	for _, m := range metrics {
		if m.TTFB > 0 {
			ttfb = append(ttfb, m.TTFB)
			r.ValidTTFB++
		}
		if m.TTFT > 0 {
			ttft = append(ttft, m.TTFT)
			r.ValidTTFT++
			switch {
			case m.TTFT > 20*time.Second:
				r.SlowTTFT5s++
				r.SlowTTFT10s++
				r.SlowTTFT20s++
			case m.TTFT > 10*time.Second:
				r.SlowTTFT5s++
				r.SlowTTFT10s++
			case m.TTFT > 5*time.Second:
				r.SlowTTFT5s++
			}
		}
		if m.Total > 0 {
			total = append(total, m.Total)
			r.ValidTotal++
		}
		if m.Asserted {
			r.AssertionChecked++
			if m.AssertOK {
				r.AssertionPassed++
			}
		}
		if m.Err != nil {
			r.Failed++
			r.Errors = append(r.Errors, m.Err.Error())
			m.TPOTs = nil // the report keeps per-request scalars only
			r.Samples = append(r.Samples, m)
			continue
		}
		successes++
		tpot = append(tpot, m.TPOTs...)
		if t := m.Total - m.TTFB; t > 0 && m.CompletionTokens > 0 {
			tps = append(tps, float64(m.CompletionTokens)/t.Seconds())
		}
		if m.CompletionTokens > 0 {
			completion = append(completion, m.CompletionTokens)
		}
		if m.PromptTokens > 0 {
			prompt = append(prompt, m.PromptTokens)
		}
		r.InputTokens += m.PromptTokens
		r.CachedTokens += m.CachedTokens
		r.AvgContentBytes += int64(m.ContentBytes)
		r.AvgChunks += int64(m.Chunks)
		m.TPOTs = nil // the report keeps per-request scalars only
		r.Samples = append(r.Samples, m)
	}
```

(Remove the old `if m.TTFB > 0 { ... }` block etc. from the success path so timing
collection is not duplicated.)

In `internal/runner/benchmark.go`, add to `BenchmarkReport`:

```go
	Started, Finished                  time.Time
	ValidTTFB, ValidTTFT, ValidTotal   int
	SlowTTFT5s, SlowTTFT10s, SlowTTFT20s int
	AssertionChecked, AssertionPassed  int
```

Set `r.Started, r.Finished = start, time.Now()` in `RunBenchmark` and `RunRate` before
returning.

In `FormatBenchmarkReport`, after the `Total:` line and before the
`if r.Mode == "throughput"` block, add:

```go
	if r.Stream {
		fmt.Fprintf(&b, "    Valid: TTFB %d/%d  TTFT %d/%d  Total %d/%d\n",
			r.ValidTTFB, r.TotalRequests, r.ValidTTFT, r.TotalRequests, r.ValidTotal, r.TotalRequests)
		fmt.Fprintf(&b, "    Slow: >5s %d/%d (all %d)  >10s %d/%d (all %d)  >20s %d/%d (all %d)\n",
			r.SlowTTFT5s, r.ValidTTFT, r.TotalRequests,
			r.SlowTTFT10s, r.ValidTTFT, r.TotalRequests,
			r.SlowTTFT20s, r.ValidTTFT, r.TotalRequests)
	} else {
		fmt.Fprintf(&b, "    Valid: Total %d/%d\n", r.ValidTotal, r.TotalRequests)
	}
	if r.AssertionChecked > 0 {
		fmt.Fprintf(&b, "    Assertion: %d/%d\n", r.AssertionPassed, r.AssertionChecked)
	}
```

In `internal/runner/json.go`, add:

```go
// ValidJSON counts timing observations that were recorded (non-zero) out of
// total_requests; missing = total_requests - count.
type ValidJSON struct {
	TTFB  int `json:"ttfb,omitempty"`
	TTFT  int `json:"ttft,omitempty"`
	Total int `json:"total"`
}

// SlowJSON counts valid TTFT observations over fixed thresholds. The
// denominators are valid.ttft (observed) and total_requests (attempts).
type SlowJSON struct {
	GT5s  int `json:"gt_5s"`
	GT10s int `json:"gt_10s"`
	GT20s int `json:"gt_20s"`
}

// AssertionJSON reports scenario answer-check results.
type AssertionJSON struct {
	Checked int `json:"checked"`
	Passed  int `json:"passed"`
}
```

Add fields to `BenchmarkJSONReport`:

```go
	StartedAt  string         `json:"started_at,omitempty"`
	FinishedAt string         `json:"finished_at,omitempty"`
	Valid      *ValidJSON     `json:"valid,omitempty"`
	Slow       *SlowJSON      `json:"slow,omitempty"`
	Assertion  *AssertionJSON `json:"assertion,omitempty"`
```

Add fields to `RequestJSON`:

```go
	StartedAt string `json:"started_at,omitempty"`
	AnswerOK  *bool  `json:"answer_ok,omitempty"`
```

In `BenchmarkReport.JSON`, fill them:

```go
	if !r.Started.IsZero() {
		j.StartedAt = r.Started.UTC().Format(time.RFC3339Nano)
	}
	if !r.Finished.IsZero() {
		j.FinishedAt = r.Finished.UTC().Format(time.RFC3339Nano)
	}
	valid := ValidJSON{TTFB: r.ValidTTFB, TTFT: r.ValidTTFT, Total: r.ValidTotal}
	if !r.Stream {
		valid.TTFB, valid.TTFT = 0, 0
	}
	j.Valid = &valid
	if r.Stream {
		j.Slow = &SlowJSON{GT5s: r.SlowTTFT5s, GT10s: r.SlowTTFT10s, GT20s: r.SlowTTFT20s}
	}
	if r.AssertionChecked > 0 {
		j.Assertion = &AssertionJSON{Checked: r.AssertionChecked, Passed: r.AssertionPassed}
	}
```

In `requestJSON`, after building `j`, before the `if m.Err != nil` branch, add:

```go
	if !m.Started.IsZero() {
		j.StartedAt = m.Started.UTC().Format(time.RFC3339Nano)
	}
	if m.Asserted {
		ok := m.AssertOK
		j.AnswerOK = &ok
	}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/runner`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/runner/metrics.go internal/runner/benchmark.go internal/runner/rate.go internal/runner/json.go internal/runner/metrics_test.go internal/runner/benchmark_test.go internal/runner/json_test.go
git commit -m "feat(runner): failure-aware benchmark statistics and report fields" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 5: `latency --scenario` CLI wiring

**Files:**
- Modify: `internal/runner/benchmark.go` (`Scenario` field)
- Modify: `internal/runner/json.go` (`Scenario` JSON field)
- Modify: `internal/cmd/benchmark.go` (scenario flag, defaults, conflicts, loop, timeout, prompt source)
- Modify: `internal/cmd/cmd_test.go` (scenario-aware mock, new tests)

**Interfaces:**
- Consumes: `cases.Scenario`, `cases.Scenarios()`, `cases.ScenarioByName` (Task 2); `registry.BenchmarkPrompt` (Task 3); report fields (Task 4).
- Produces: `latency --scenario short|long-input|long-output|all`; `BenchmarkReport.Scenario` / JSON `scenario`; `scenarioPromptSource`; `benchmarkTimeout(totalRequests int)`.

- [ ] **Step 1: Add the scenario-aware mock and failing tests**

In `internal/cmd/cmd_test.go`, add helpers:

```go
var computeRe = regexp.MustCompile(`Compute (\d+) plus (\d+)`)

// scenarioAnswer returns the deterministic answer for a scenario prompt, or
// "" when the prompt is not a scenario prompt.
func scenarioAnswer(prompt string) string {
	if m := computeRe.FindStringSubmatch(prompt); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		return strconv.Itoa(a + b)
	}
	if strings.Contains(prompt, "JSON array of every integer from 1 through 100") {
		ints := make([]int, 100)
		for i := range ints {
			ints[i] = i + 1
		}
		b, _ := json.Marshal(ints)
		return string(b)
	}
	return ""
}
```

(imports: add `regexp`, `strconv`).

Inside `apiMockHandler`, add text payload builders and scenario branches:

- chat:
```go
	chatText := func(text string) payload {
		ev, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text}}}})
		js, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": text}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
		return payload{
			events: []string{string(ev), `{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, "[DONE]"},
			json:   string(js),
		}
	}
```
at the top of `chatPayload`: `if len(req.Messages) > 0 { if ans := scenarioAnswer(req.Messages[0].Content); ans != "" { return chatText(ans) } }`.

- responses `responsesText`:
```go
	responsesText := func(text string) payload {
		ev, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text})
		js, _ := json.Marshal(map[string]any{
			"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": text}}}},
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
		return payload{
			events: []string{string(ev), `{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":5}}}`, "[DONE]"},
			json:   string(js),
		}
	}
```
at the top of `responsesPayload`: `if s, ok := req.Input.(string); ok { if ans := scenarioAnswer(s); ans != "" { return responsesText(ans) } }`.

- messages `messagesText`:
```go
	messagesText := func(text string) payload {
		delta, _ := json.Marshal(map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": text}})
		js, _ := json.Marshal(map[string]any{
			"content":     []any{map[string]any{"type": "text", "text": text}},
			"stop_reason": "end_turn",
			"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
		return payload{
			events: []string{
				`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
				`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
				string(delta),
				`{"type":"content_block_stop"}`,
				`{"type":"message_delta","usage":{"input_tokens":10,"output_tokens":5}}`,
				`{"type":"message_stop"}`,
			},
			json: string(js),
		}
	}
```
at the top of `messagesPayload`: `if len(req.Messages) > 0 { if s, ok := req.Messages[0].Content.(string); ok { if ans := scenarioAnswer(s); ans != "" { return messagesText(ans) } } }`.

Then add tests:

```go
func TestLatencyScenarioShort(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "scenario.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--scenario", "short", "--iterations", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"scenario=short  iterations=2  concurrency=1",
		"Valid: TTFB 2/2  TTFT 2/2  Total 2/2",
		"Slow: >5s 0/2 (all 2)",
		"Assertion: 2/2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 1 {
		t.Fatalf("got %d reports, want 1", len(reports))
	}
	r := reports[0]
	if r.Scenario != "short" || r.Prompt != "short" {
		t.Errorf("scenario/prompt = %q/%q, want short/short", r.Scenario, r.Prompt)
	}
	if r.Iterations != 2 || r.Concurrency != 1 || r.TotalRequests != 2 {
		t.Errorf("run params wrong: %+v", r)
	}
	if r.Assertion == nil || r.Assertion.Checked != 2 || r.Assertion.Passed != 2 {
		t.Errorf("Assertion = %+v, want checked=2 passed=2", r.Assertion)
	}
	if r.Valid == nil || r.Valid.TTFB != 2 || r.Valid.TTFT != 2 || r.Valid.Total != 2 {
		t.Errorf("Valid = %+v, want 2/2/2", r.Valid)
	}
	if r.Slow == nil {
		t.Error("streamed scenario report missing slow")
	}
	if r.StartedAt == "" || r.FinishedAt == "" {
		t.Error("report missing started_at/finished_at")
	}
	if len(r.Requests) != 2 {
		t.Fatalf("Requests = %d, want 2", len(r.Requests))
	}
	for i, req := range r.Requests {
		if req.AnswerOK == nil || !*req.AnswerOK {
			t.Errorf("request[%d].answer_ok = %v, want true", i, req.AnswerOK)
		}
		if req.StartedAt == "" {
			t.Errorf("request[%d] missing started_at", i)
		}
	}
}

func TestLatencyScenarioDefaults(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "latency", "--scenario", "short")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"scenario=short  iterations=20  concurrency=1",
		"20 iters x 1 concurrency = 20 requests",
		"Assertion: 20/20",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
}

func TestLatencyScenarioAllFormats(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "all.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency",
		"--scenario", "all", "--api-format", "all", "--iterations", "1")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if got := strings.Count(out, "scenario="); got != 9 {
		t.Errorf("scenario headers = %d, want 9\noutput:\n%s", got, out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	want := []struct{ format, scenario string }{
		{"chat", "short"}, {"chat", "long-input"}, {"chat", "long-output"},
		{"responses", "short"}, {"responses", "long-input"}, {"responses", "long-output"},
		{"messages", "short"}, {"messages", "long-input"}, {"messages", "long-output"},
	}
	if len(reports) != len(want) {
		t.Fatalf("got %d reports, want %d", len(reports), len(want))
	}
	for i, w := range want {
		r := reports[i]
		if r.APIFormat != w.format || r.Scenario != w.scenario {
			t.Errorf("reports[%d] = %s/%s, want %s/%s", i, r.APIFormat, r.Scenario, w.format, w.scenario)
		}
		if r.Assertion == nil || r.Assertion.Checked != 1 || r.Assertion.Passed != 1 {
			t.Errorf("reports[%d] Assertion = %+v, want 1/1", i, r.Assertion)
		}
	}
}

// wrongAnswerHandler streams a wrong answer to every request.
func wrongAnswerHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, `{"choices":[{"delta":{"content":"wrong"}}]}`)
		sse(w, `{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
		sse(w, "[DONE]")
	}
}

func TestLatencyScenarioAssertionFailure(t *testing.T) {
	server := httptest.NewServer(wrongAnswerHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "wrong.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--scenario", "short", "--iterations", "2")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Assertion: 0/2") {
		t.Errorf("output missing Assertion: 0/2\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	r := reports[0]
	if r.Failed != 0 {
		t.Errorf("Failed = %d, want 0 (transport succeeded)", r.Failed)
	}
	if r.Assertion == nil || r.Assertion.Checked != 2 || r.Assertion.Passed != 0 {
		t.Errorf("Assertion = %+v, want checked=2 passed=0", r.Assertion)
	}
	for i, req := range r.Requests {
		if req.AnswerOK == nil || *req.AnswerOK {
			t.Errorf("request[%d].answer_ok = %v, want false", i, req.AnswerOK)
		}
	}
}

func TestLatencyScenarioValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	code, out := runRoot(t, "--config", cfg, "latency", "--scenario", "nope")
	if code != 2 || !strings.Contains(out, "unknown --scenario") {
		t.Errorf("unknown scenario: code = %d, out = %q", code, out)
	}
	code, out = runRoot(t, "--config", cfg, "latency", "--scenario", "short", "--input-tokens", "10")
	if code != 2 || !strings.Contains(out, "--scenario cannot be combined with --input-tokens or --prompt-salt") {
		t.Errorf("input-tokens conflict: code = %d, out = %q", code, out)
	}
	code, out = runRoot(t, "--config", cfg, "latency", "--scenario", "short", "--rps", "5", "--duration", "1s")
	if code != 2 || !strings.Contains(out, "--scenario cannot be combined with --rps/--duration") {
		t.Errorf("rate conflict: code = %d, out = %q", code, out)
	}
}

func TestLatencyScenarioNoStream(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "--no-stream", "latency", "--scenario", "short", "--iterations", "1")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Assertion: 1/1") || !strings.Contains(out, "Valid: Total 1/1") {
		t.Errorf("non-stream scenario output missing assertion/valid\noutput:\n%s", out)
	}
	if strings.Contains(out, "TTFB:") || strings.Contains(out, "Slow:") {
		t.Errorf("non-stream scenario output must omit TTFB/Slow\noutput:\n%s", out)
	}
}

func TestBenchmarkTimeoutScales(t *testing.T) {
	if got := benchmarkTimeout(0); got != 10*time.Minute {
		t.Errorf("timeout(0) = %v, want 10m", got)
	}
	if got := benchmarkTimeout(5); got != 10*time.Minute {
		t.Errorf("timeout(5) = %v, want 10m floor", got)
	}
	if got := benchmarkTimeout(10); got != 20*time.Minute {
		t.Errorf("timeout(10) = %v, want 20m", got)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/cmd -run 'TestLatencyScenario|TestBenchmarkTimeoutScales'`
Expected: FAIL — `--scenario` flag unknown; `benchmarkTimeout` takes two args; `Scenario` report field undefined.

- [ ] **Step 3: Implement the runner fields and cmd wiring**

In `internal/runner/benchmark.go`, add `Scenario string` to `BenchmarkReport` (after `Prompt`).
In `internal/runner/json.go`, add `Scenario string `json:"scenario,omitempty"`` to
`BenchmarkJSONReport` and set `Scenario: r.Scenario` in `JSON()`.

In `internal/cmd/benchmark.go`:
- Add `Scenario string` to `benchOpts`.
- In `newLatencyCmd`, add:

```go
	cmd.Flags().StringVar(&o.Scenario, "scenario", "", "run the scenario suite: short, long-input, long-output, or all")
```

- In `runBenchmark`, after the existing flag validations and before `loadConfig`, add:

```go
	var scenarios []cases.Scenario
	if o.Scenario != "" {
		if o.InputTokens > 0 || o.PromptSalt {
			fmt.Fprintln(errOut, "--scenario cannot be combined with --input-tokens or --prompt-salt")
			return 2
		}
		if o.RPS > 0 || o.Duration > 0 {
			fmt.Fprintln(errOut, "--scenario cannot be combined with --rps/--duration")
			return 2
		}
		if o.Scenario == "all" {
			scenarios = cases.Scenarios()
		} else {
			sc, ok := cases.ScenarioByName(o.Scenario)
			if !ok {
				fmt.Fprintf(errOut, "unknown --scenario %q (want short, long-input, long-output, or all)\n", o.Scenario)
				return 2
			}
			scenarios = []cases.Scenario{sc}
		}
		if !cmd.Flags().Changed("iterations") {
			o.Iterations = 20
		}
		if !cmd.Flags().Changed("concurrency") {
			o.Concurrency = 1
		}
	}
```

- Change the plain prompt source to wrap text:

```go
	promptOf := func() registry.BenchmarkPrompt { return registry.BenchmarkPrompt{Text: prompt} }
```

and the salted branch:

```go
		promptOf = func() registry.BenchmarkPrompt {
			return registry.BenchmarkPrompt{Text: cases.FillerPromptSalt(o.InputTokens)}
		}
```

- Add the scenario prompt source helper:

```go
// scenarioPromptSource returns a per-request prompt source for one scenario
// run: request k gets sample index k, with a check bound to the same index.
func scenarioPromptSource(sc cases.Scenario) func() registry.BenchmarkPrompt {
	var n atomic.Int64
	return func() registry.BenchmarkPrompt {
		i := int(n.Add(1) - 1)
		return registry.BenchmarkPrompt{
			Text:  sc.Prompt(i),
			Check: func(content string) bool { return sc.Check(i, content) },
		}
	}
}
```

- Replace `benchmarkTimeout`:

```go
// benchmarkTimeout gives each wave request up to 120s, plus a floor of 10
// minutes for the whole command.
func benchmarkTimeout(totalRequests int) time.Duration {
	t := time.Duration(totalRequests) * 120 * time.Second
	if t < 10*time.Minute {
		t = 10 * time.Minute
	}
	return t
}
```

- Timeout computation:

```go
	scenarioRuns := len(scenarios)
	if scenarioRuns == 0 {
		scenarioRuns = 1
	}
	totalRequests := len(formats) * len(cfg.Models) * scenarioRuns * o.Iterations * o.Concurrency
	timeout := benchmarkTimeout(totalRequests)
	if o.RPS > 0 {
		timeout = o.Duration + rateDrainTimeout
	}
```

- Restructure the format/model loop as:

```go
	type benchmarkRun struct {
		scenario *cases.Scenario
		promptOf func() registry.BenchmarkPrompt
		label    string
	}
	var jsonReports []runner.BenchmarkJSONReport
	code := 0
	first := true
	for _, f := range formats {
		bc := f.Benchmark(p)
		for _, m := range cfg.Models {
			var runs []benchmarkRun
			if len(scenarios) == 0 {
				runs = []benchmarkRun{{promptOf: promptOf, label: promptLabel}}
			} else {
				for i := range scenarios {
					sc := scenarios[i]
					runs = append(runs, benchmarkRun{
						scenario: &sc,
						promptOf: scenarioPromptSource(sc),
						label:    sc.Name,
					})
				}
			}
			for _, rr := range runs {
				if !first {
					fmt.Fprintln(out)
				}
				first = false
				fmt.Fprintf(out, "base_url: %s  model: %s\n", cfg.BaseURL, m)
				if o.RPS > 0 {
					fmt.Fprintf(out, "rps=%.1f  duration=%s  prompt=%s\n\n", o.RPS, o.Duration, rr.label)
				} else if rr.scenario != nil {
					fmt.Fprintf(out, "scenario=%s  iterations=%d  concurrency=%d\n\n",
						rr.scenario.Name, o.Iterations, o.Concurrency)
				} else {
					fmt.Fprintf(out, "iterations=%d  concurrency=%d  prompt=%s\n\n",
						o.Iterations, o.Concurrency, rr.label)
				}

				var rep runner.BenchmarkReport
				if o.RPS > 0 {
					rep = runner.RunRate(ctx, bc, m, rr.promptOf, o.RPS, o.Duration, o.MaxInFlight, errOut)
				} else {
					rep = runner.RunBenchmark(ctx, bc, m, rr.promptOf, o.Iterations, o.Concurrency, errOut)
				}
				rep.Stream = p.Stream
				rep.Mode = o.Mode
				rep.Prompt = rr.label
				if rr.scenario != nil {
					rep.Scenario = rr.scenario.Name
				}
				jsonReports = append(jsonReports, rep.JSON(m, cfg.BaseURL, f.Name))
				fmt.Fprintln(out, runner.FormatBenchmarkReport(rep))
				if rep.Failed > 0 || rep.AssertionChecked > rep.AssertionPassed {
					code = 1
				}
			}
		}
	}
```

(add the `"sync/atomic"` import).

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/cmd -run 'TestLatency|TestThroughput|TestBenchmark|TestRate'`
Expected: PASS (including existing latency/throughput/rate tests).

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/runner/benchmark.go internal/runner/json.go internal/cmd/benchmark.go internal/cmd/cmd_test.go
git commit -m "feat(cmd): add latency scenario suite with answer assertions" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 6: `--fresh-connection` and messages thinking off

**Files:**
- Modify: `internal/httpx/httpx.go` (`FreshClient`)
- Modify: `internal/registry/registry.go` (`Params.FreshConnection`)
- Modify: `internal/chat/cases.go`, `internal/responses/cases.go`, `internal/messages/cases.go`
- Modify: `internal/messages/benchmark.go` (`reasoningEffort`, thinking disabled)
- Modify: `internal/cmd/benchmark.go` (flag, Params, header suffix, report field)
- Modify: `internal/runner/benchmark.go`, `internal/runner/json.go` (`FreshConnection`)
- Modify tests: `internal/messages/cases_test.go`, `internal/cmd/cmd_test.go`

**Interfaces:**
- Consumes: `registry.Params`, `BenchmarkReport`, `BenchmarkJSONReport`.
- Produces:
  - `httpx.FreshClient() *http.Client`
  - `registry.Params.FreshConnection bool`
  - `BenchmarkReport.FreshConnection bool`, JSON `fresh_connection` (omitempty)
  - messages `BenchmarkCase.reasoningEffort` mapping `"none"` → `Request.Thinking = &Thinking{Type: "disabled"}`

- [ ] **Step 1: Write the failing tests**

Add to `internal/messages/cases_test.go`:

```go
func TestBenchmarkReasoningEffortNoneDisablesThinking(t *testing.T) {
	for _, tc := range []struct {
		effort   string
		wantType string
	}{
		{"none", "disabled"},
		{"high", ""},
	} {
		t.Run(tc.effort, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req := decodeRequest(t, r)
				if tc.wantType == "" {
					if req.Thinking != nil {
						t.Errorf("thinking = %+v, want nil for effort %q", req.Thinking, tc.effort)
					}
				} else if req.Thinking == nil || req.Thinking.Type != tc.wantType {
					t.Errorf("thinking = %+v, want type %q", req.Thinking, tc.wantType)
				}
				msgStream(w, "pong")
			}))
			defer server.Close()

			bc := Format().Benchmark(registry.Params{
				Config:          &config.Config{BaseURL: server.URL, APIKey: "k"},
				Stream:          true,
				ReasoningEffort: tc.effort,
			})
			if m := bc.Run(context.Background(), "m", "p"); m.Err != nil {
				t.Fatalf("unexpected error: %v", m.Err)
			}
		})
	}
}
```

(imports `config`/`registry` already present in `messages/cases_test.go`; verify.)

Add to `internal/cmd/cmd_test.go`:

```go
func TestFreshConnectionFlag(t *testing.T) {
	// Default run reuses one keep-alive connection across serial requests.
	var mu sync.Mutex
	defaultSeen := map[string]bool{}
	base := apiMockHandler(t)
	defaultServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defaultSeen[r.RemoteAddr] = true
		mu.Unlock()
		base(w, r)
	}))
	defer defaultServer.Close()
	cfg := writeConfig(t, t.TempDir(), defaultServer.URL)

	code, out := runRoot(t, "--config", cfg, "latency", "--iterations", "2", "--concurrency", "1")
	if code != 0 {
		t.Fatalf("default run: exit code = %d, want 0\noutput:\n%s", code, out)
	}
	mu.Lock()
	reused := len(defaultSeen)
	mu.Unlock()
	if reused != 1 {
		t.Errorf("default serial run used %d connections, want 1 (keep-alive reuse)", reused)
	}

	// --fresh-connection opens a new connection per request and records it.
	freshSeen := map[string]bool{}
	freshBase := apiMockHandler(t)
	freshServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		freshSeen[r.RemoteAddr] = true
		mu.Unlock()
		freshBase(w, r)
	}))
	defer freshServer.Close()
	freshCfg := writeConfig(t, t.TempDir(), freshServer.URL)
	outPath := filepath.Join(t.TempDir(), "fresh.json")

	code, out = runRoot(t, "--config", freshCfg, "-o", outPath, "latency",
		"--iterations", "2", "--concurrency", "1", "--fresh-connection")
	if code != 0 {
		t.Fatalf("fresh run: exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "fresh_connection=true") {
		t.Errorf("output missing fresh_connection=true\noutput:\n%s", out)
	}
	mu.Lock()
	opened := len(freshSeen)
	mu.Unlock()
	if opened != 2 {
		t.Errorf("fresh-connection run used %d connections, want 2 (one per request)", opened)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if !reports[0].FreshConnection {
		t.Error("report fresh_connection = false, want true")
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/messages -run TestBenchmarkReasoningEffortNoneDisablesThinking`
Expected: FAIL — `Thinking` not sent (`got == nil` for effort `none`).

Run: `go test ./internal/cmd -run TestFreshConnectionFlag`
Expected: FAIL — unknown flag `--fresh-connection`; `BenchmarkJSONReport.FreshConnection` undefined.

- [ ] **Step 3: Implement the fresh client, messages reasoning, and wiring**

In `internal/httpx/httpx.go` (add `"crypto/tls"` import):

```go
// FreshClient returns an HTTP client that opens a new connection for every
// request: keep-alive reuse is disabled and HTTP/2 multiplexing is turned off
// so each request pays its own TCP/TLS setup.
func FreshClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableKeepAlives = true
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	return &http.Client{Transport: tr}
}
```

In `internal/registry/registry.go`, add to `Params`:

```go
	// FreshConnection disables connection reuse for benchmark requests.
	FreshConnection bool
```

In `internal/chat/cases.go`, `internal/responses/cases.go`, `internal/messages/cases.go`,
import `"llm-api-test/internal/httpx"` and update the `Benchmark` constructor:

- chat:
```go
		Benchmark: func(p registry.Params) registry.BenchmarkCase {
			client := New(p.Config.BaseURL, p.Config.APIKey, p.Debug, p.Stream)
			if p.FreshConnection {
				client.oc.HTTP = httpx.FreshClient()
			}
			return &BenchmarkCase{
				client:          client,
				maxTokens:       p.MaxOutputTokens,
				reasoningEffort: p.ReasoningEffort,
			}
		},
```
- responses:
```go
		Benchmark: func(p registry.Params) registry.BenchmarkCase {
			client := New(p.Config.BaseURL, p.Config.APIKey, p.Debug, p.Stream)
			if p.FreshConnection {
				client.oc.HTTP = httpx.FreshClient()
			}
			return &BenchmarkCase{
				client:          client,
				maxTokens:       p.MaxOutputTokens,
				reasoningEffort: p.ReasoningEffort,
			}
		},
```
- messages:
```go
		Benchmark: func(p registry.Params) registry.BenchmarkCase {
			client := New(p.Config.BaseURL, p.Config.APIKey, p.Debug, p.Stream)
			if p.FreshConnection {
				client.http = httpx.FreshClient()
			}
			return &BenchmarkCase{
				client:          client,
				maxTokens:       p.MaxOutputTokens,
				reasoningEffort: p.ReasoningEffort,
			}
		},
```

In `internal/messages/benchmark.go`:

```go
type BenchmarkCase struct {
	client          *Client
	maxTokens       int    // generation cap; 0 = default 4096
	reasoningEffort string // "none" maps to thinking {"type":"disabled"}
}
```

and in `Run`, before `Send`:

```go
	if c.reasoningEffort == "none" {
		req.Thinking = &Thinking{Type: "disabled"}
	}
```

In `internal/cmd/benchmark.go`:
- `benchOpts` add `FreshConnection bool`.
- `addBenchmarkFlags`:

```go
	cmd.Flags().BoolVar(&o.FreshConnection, "fresh-connection", false, "open a new connection per request (disable keep-alive reuse)")
```

and update the `--reasoning-effort` help to:

```go
	cmd.Flags().StringVar(&o.ReasoningEffort, "reasoning-effort", o.ReasoningEffort, "reasoning effort for reasoning-capable formats; none disables thinking (chat reasoning_effort, responses reasoning.effort, messages thinking disabled)")
```

- `Params`:

```go
	p := registry.Params{
		Config:          cfg,
		Stream:          !noStream,
		Debug:           debugWriter(),
		MaxOutputTokens: o.MaxOutputTokens,
		ReasoningEffort: o.ReasoningEffort,
		FreshConnection: o.FreshConnection,
	}
```

- Header suffix: compute once before loops:

```go
	freshSuffix := ""
	if o.FreshConnection {
		freshSuffix = "  fresh_connection=true"
	}
```

and append `%s` with `freshSuffix` to the three header lines (`rps=... prompt=%s%s`,
`scenario=... concurrency=%d%s`, `iterations=... prompt=%s%s`).

- Before `rep.JSON(...)`:

```go
	rep.FreshConnection = o.FreshConnection
```

In `internal/runner/benchmark.go`, add `FreshConnection bool` to `BenchmarkReport`.
In `internal/runner/json.go`, add `FreshConnection bool `json:"fresh_connection,omitempty"``
to `BenchmarkJSONReport` and set `FreshConnection: r.FreshConnection` in `JSON()`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/messages -run TestBenchmarkReasoningEffortNoneDisablesThinking`
Expected: PASS.

Run: `go test ./internal/cmd -run TestFreshConnectionFlag`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/httpx/httpx.go internal/registry/registry.go internal/chat/cases.go internal/responses/cases.go internal/messages/cases.go internal/messages/benchmark.go internal/cmd/benchmark.go internal/runner/benchmark.go internal/runner/json.go internal/messages/cases_test.go internal/cmd/cmd_test.go
git commit -m "feat(bench): add --fresh-connection and messages thinking-off mapping" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 7: Documentation

**Files:**
- Modify: `README.md`
- Modify: `docs/design.md`
- Modify: `.claude/skills/llm-api-test/SKILL.md`

**Interfaces:**
- Consumes: all behavior from Tasks 1–6.
- Produces: user-facing docs for the scenario suite, new flags, report fields, and TTFT definition.

- [ ] **Step 1: Update `README.md`**

- Benchmark flags: add `--scenario` (latency only; values `short`, `long-input`, `long-output`, `all`; conflicts with `--input-tokens`/`--prompt-salt`/rate mode), `--fresh-connection`; update `--reasoning-effort` to mention messages `none` → `thinking: {"type":"disabled"}`.
- Add a "Latency scenarios" paragraph/example:
  ```bash
  # three-scenario latency measurement: 20 x 1 serial per scenario per format
  ./llm-api-test latency --scenario all --api-format all --reasoning-effort none --fresh-connection
  ```
  Explain: `short`, `long-input` (180-line prefix + short task), `long-output` (JSON array 1..100); each sample varies; answer assertions reported as `Assertion: passed/checked`; assertion failure exits 1; default 20 iterations × 1 concurrency, flags override.
- Update the latency output example to include:
  ```
      Valid: TTFB 50/50  TTFT 50/50  Total 50/50
      Slow: >5s 0/50 (all 50)  >10s 0/50 (all 50)  >20s 0/50 (all 50)
  ```
- Document: TTFT = first content text delta on all three protocols (reasoning/thinking excluded); TTFB = first response body byte; failed requests keep observed timings and stay in denominators (`Valid:` shows observed/total); percentiles are nearest-rank; default connections are reused (keep-alive) unless `--fresh-connection`.

- [ ] **Step 2: Update `docs/design.md`**

- Add `--scenario` and `--fresh-connection` to the latency/throughput flags block; update `--reasoning-effort`.
- Add scenario mode behavior (default 20×1, conflicts, report labels, exit code on assertion failure) and timeout scaling (`total wave requests × 120s`, 10m floor; rate mode unchanged).
- Update metric definitions: content-only TTFT; valid/slow/assertion counts; failure accounting.
- Add the new JSON fields to the benchmark JSON schema (`scenario`, `started_at`, `finished_at`, `fresh_connection`, `valid`, `slow`, `assertion`, per-request `started_at`, `answer_ok`).

- [ ] **Step 3: Update `.claude/skills/llm-api-test/SKILL.md`**

- Latency row / cost: mention `--scenario all` defaults (20 × 1 per scenario per format; 180 requests across 3 formats).
- Benchmark commands: add scenario example + defaults/conflicts; mention `--fresh-connection`; update `--reasoning-effort` bullet (messages `none` → `thinking: disabled`); update the "prompt is fixed per command" bullet for `--scenario`.
- Reading results: TTFT excludes reasoning/thinking on all protocols; `Valid:`/`Slow:` lines and `Assertion:` line; assertion failure exits 1; failed requests remain in timing denominators. Note differences from the reference package: keep-alive reuse by default, nearest-rank percentiles.

- [ ] **Step 4: Verify**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

- [ ] **Step 5: Commit**

```bash
git add README.md docs/design.md .claude/skills/llm-api-test/SKILL.md
git commit -m "docs: document latency scenarios, failure-aware stats and controls" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```
