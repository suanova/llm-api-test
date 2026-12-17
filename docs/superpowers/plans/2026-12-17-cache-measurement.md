# Cache measurement: AB group design, responses support, honest field accounting — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an opt-in controlled AB-groups cache mode to `cache`, add responses cache support to both designs, and make cache field/denominator accounting honest and contract-aware.

**Architecture:** `cases.CacheGroupPlan` builds deterministic group probes (random namespace/prefixes, 140-line prompts); each format implements `registry.CacheGroupCase.RunProbe` (streamed request + usage presence extraction); the runner aggregates phase stats, paired warm−cold TTFT and pollution for groups, and applies a total-input contract to both groups and the existing session design; the CLI gains `--design`, `--groups`, `--cache-wait`, `--messages-total-input` and `--reasoning-effort`.

**Tech Stack:** Go 1.26, cobra, `net/http/httptest` mocks, existing `internal/registry` / `internal/runner` / `internal/cmd` structure, `crypto/sha256` + `crypto/rand`.

**Spec:** `docs/superpowers/specs/2026-12-17-cache-measurement-design.md`

## Global Constraints

- Code comments and commit messages must be in English.
- Run `make verify` and `make test` before every code commit.
- Existing default `cache` behavior (session design, questions/prefix/tools, turns default) stays except the intended accounting/contract changes in the spec.
- Field presence is judged from raw usage JSON: a key with value `0` is observed; an absent key is missing.
- JSON report changes are additive where possible; the new groups report is a separate type.
- Do not add new dependencies (stdlib + cobra + yaml.v3 only).

## Review Focus

For each item below the owning task has a test that pins the behavior:

1. **Present-zero vs absent fields** — a usage key with value `0` counts as observed; an absent key is missing and must not count as zero hits or turn "field never reported" into `no cache observed`. Pinned by `TestJSONPathPresent`, format cache/probe presence tests (Tasks 2–3) and runner verdict tests (Tasks 4–5).
2. **Total-input contract math** — token coverage / token-weighted rates use only valid pairs (hit + input observed) under a known contract; messages default `unconfirmed` omits rates/derived totals; `exclusive` uses input+cached+write and `inclusive` uses input. Pinned by runner contract tests and CLI messages-flag tests (Tasks 4, 6).
3. **Groups mechanics** — even/odd phase order, unique warm/cold prefixes, wait after prewarm, serial execution; paired TTFT only over complete warm1/cold/warm2 triples with signed median; cold pollution counted; failed probes continue and their partial observations participate. Pinned by cases/runner/cmd tests (Tasks 1, 5, 6).
4. **Responses cache support** — session request shape (instructions + tools + growing input history), `input_tokens_details.cached_tokens` parsing in plain and streamed responses, and `--api-format all` including responses in both designs. Pinned by responses cache tests (Tasks 2–3) and cmd e2e tests (Task 6).
5. **CLI flags, validation, timeout** — default design remains session; wrong-design flags exit 2; `--no-stream` rejected per design; timeout scales across formats/models/turns/groups and includes group waits. Pinned by `TestCacheFlagValidation` extensions and `TestCacheTimeoutScales` (Task 6).

---

### Task 1: Registry cache probe types + contract enum + cases group plan

**Files:**
- Modify: `internal/registry/registry.go`
- Create: `internal/cases/cache_groups.go`
- Test: `internal/cases/cache_groups_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `registry.CacheProbe{Group int; Phase, Branch, Prompt string}`
  - `registry.CacheProbeResult{InputTokens, Cached, CacheWrite int; HitObserved, InputObserved bool; Content string; TTFB, TTFT, Total time.Duration; Err error}`
  - `registry.CacheGroupCase` interface (`ID()`, `Desc()`, `RunProbe(ctx, model, probe) *CacheProbeResult`)
  - `registry.Format.CacheGroups func(Params) CacheGroupCase`
  - `registry.TotalInputContract` + `ContractInclusive`, `ContractExclusive`, `ContractUnconfirmed`
  - `cases.CacheGroupPrefixLines`, `cases.CacheGroupAnswer`, `cases.CacheNamespace()`, `cases.CacheGroupPhases(group int) []string`, `cases.CacheGroupPrefix(namespace, format string, group int, branch string) string`, `cases.CacheGroupPrompt(...)`, `cases.CacheGroupPlan(format string, groups int, namespace string) []registry.CacheProbe`

- [ ] **Step 1: Write the failing tests**

Create `internal/cases/cache_groups_test.go`:

```go
package cases

import (
	"strings"
	"testing"
)

func TestCacheGroupPhasesOrder(t *testing.T) {
	if got := CacheGroupPhases(0); strings.Join(got, ",") != "prewarm,warm1,cold,warm2" {
		t.Errorf("even group phases = %v, want prewarm,warm1,cold,warm2", got)
	}
	if got := CacheGroupPhases(1); strings.Join(got, ",") != "prewarm,cold,warm1,warm2" {
		t.Errorf("odd group phases = %v, want prewarm,cold,warm1,warm2", got)
	}
}

func TestCacheGroupPlan(t *testing.T) {
	plan := CacheGroupPlan("chat", 2, "ns")
	if len(plan) != 8 {
		t.Fatalf("plan len = %d, want 8", len(plan))
	}
	wantPhases := []string{"prewarm", "warm1", "cold", "warm2", "prewarm", "cold", "warm1", "warm2"}
	wantGroups := []int{0, 0, 0, 0, 1, 1, 1, 1}
	wantBranch := []string{"warm", "warm", "cold", "warm", "warm", "cold", "warm", "warm"}
	for i, p := range plan {
		if p.Group != wantGroups[i] || p.Phase != wantPhases[i] || p.Branch != wantBranch[i] {
			t.Errorf("plan[%d] = %+v, want group=%d phase=%s branch=%s",
				i, p, wantGroups[i], wantPhases[i], wantBranch[i])
		}
		if p.Prompt == "" {
			t.Errorf("plan[%d] has empty prompt", i)
		}
	}
}

func TestCacheGroupPromptShape(t *testing.T) {
	p := CacheGroupPrompt("ns", "chat", 0, "warm")
	lines := strings.Split(p, "\n")
	if len(lines) != CacheGroupPrefixLines+2 {
		t.Fatalf("prompt lines = %d, want %d", len(lines), CacheGroupPrefixLines+2)
	}
	if lines[0] != CacheGroupPrefix("ns", "chat", 0, "warm") || len(lines[0]) != 64 {
		t.Errorf("prefix line = %q (len %d), want 64-char CacheGroupPrefix", lines[0], len(lines[0]))
	}
	if !strings.HasPrefix(lines[1], "inventory_0000:") {
		t.Errorf("first inventory line = %q", lines[1])
	}
	if !strings.HasPrefix(lines[CacheGroupPrefixLines], "inventory_0139:") {
		t.Errorf("last inventory line = %q", lines[CacheGroupPrefixLines])
	}
	if lines[len(lines)-1] != "Return exactly CACHE_OK." {
		t.Errorf("task line = %q, want Return exactly CACHE_OK.", lines[len(lines)-1])
	}
}

func TestCacheGroupPrefixesUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range []string{
		CacheGroupPrefix("ns", "chat", 0, "warm"),
		CacheGroupPrefix("ns", "chat", 0, "cold"),
		CacheGroupPrefix("ns", "chat", 1, "warm"),
		CacheGroupPrefix("ns", "messages", 0, "warm"),
		CacheGroupPrefix("other", "chat", 0, "warm"),
	} {
		if len(p) != 64 {
			t.Errorf("prefix %q: len = %d, want 64", p, len(p))
		}
		if seen[p] {
			t.Errorf("duplicate prefix %q", p)
		}
		seen[p] = true
	}
}

func TestCacheNamespaceUnique(t *testing.T) {
	a, b := CacheNamespace(), CacheNamespace()
	if len(a) != 32 {
		t.Errorf("namespace %q len = %d, want 32 hex chars", a, len(a))
	}
	if a == b {
		t.Error("two namespaces are equal, want random per call")
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/cases -run 'TestCacheGroup|TestCacheNamespace'`
Expected: FAIL (build error: undefined `CacheGroupPhases`, `CacheGroupPlan`, etc.).

- [ ] **Step 3: Implement the registry types and cases plan**

In `internal/registry/registry.go`, add after `CacheCase`:

```go
// CacheProbe describes one groups-design cache request.
type CacheProbe struct {
	Group  int
	Phase  string // prewarm | warm1 | cold | warm2
	Branch string // warm | cold
	Prompt string
}

// CacheProbeResult is one groups-design probe's observed outcome.
type CacheProbeResult struct {
	InputTokens   int    // raw provider input token count (prompt_tokens / input_tokens)
	Cached        int    // cache-hit tokens reported
	CacheWrite    int    // cache-write tokens reported
	HitObserved   bool   // provider reported a cache-hit field (value may be 0)
	InputObserved bool   // provider reported an input-token field
	Content       string // response text, used for the CACHE_OK assertion
	TTFB, TTFT, Total time.Duration
	Err           error
}

// CacheGroupCase sends one groups-design probe; all probes are streamed.
type CacheGroupCase interface {
	ID() string
	Desc() string
	RunProbe(ctx context.Context, model string, probe CacheProbe) *CacheProbeResult
}

// TotalInputContract says how cached tokens relate to the reported input count.
type TotalInputContract string

const (
	ContractInclusive   TotalInputContract = "inclusive"   // input count includes cache reads/writes
	ContractExclusive   TotalInputContract = "exclusive"   // input count excludes cache reads/writes
	ContractUnconfirmed TotalInputContract = "unconfirmed" // semantics unknown; no coverage
)
```

Add to `Format`:

```go
	CacheGroups func(Params) CacheGroupCase // nil when the format has no groups cache test
```

Create `internal/cases/cache_groups.go`:

```go
package cases

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"llm-api-test/internal/registry"
)

const (
	// CacheGroupPrefixLines is the number of synthetic inventory lines in a
	// groups-design prompt prefix.
	CacheGroupPrefixLines = 140
	// CacheGroupAnswer is the exact answer every group probe must return.
	CacheGroupAnswer = "CACHE_OK"
)

// CacheNamespace returns a fresh random run namespace (16 random bytes hex).
func CacheNamespace() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("cache namespace: %v", err))
	}
	return hex.EncodeToString(b[:])
}

// CacheGroupPhases returns the phase order for group g: even groups run
// prewarm, warm1, cold, warm2; odd groups run prewarm, cold, warm1, warm2.
func CacheGroupPhases(group int) []string {
	if group%2 == 0 {
		return []string{"prewarm", "warm1", "cold", "warm2"}
	}
	return []string{"prewarm", "cold", "warm1", "warm2"}
}

// CacheGroupPrefix returns the 64-char sha256 hex prefix for one group branch.
func CacheGroupPrefix(namespace, format string, group int, branch string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%s", namespace, format, group, branch)))
	return hex.EncodeToString(sum[:])
}

// CacheGroupPrompt builds the deterministic prompt for one group probe.
func CacheGroupPrompt(namespace, format string, group int, branch string) string {
	lines := make([]string, CacheGroupPrefixLines)
	for i := range lines {
		lines[i] = fmt.Sprintf("inventory_%04d: synthetic record code %d, inert ledger entry %d.",
			i, i*31%997, i*13%991)
	}
	return CacheGroupPrefix(namespace, format, group, branch) + "\n" +
		strings.Join(lines, "\n") + "\nReturn exactly CACHE_OK."
}

// CacheGroupPlan returns the ordered probes for one format's group run
// (groups x 4 probes).
func CacheGroupPlan(format string, groups int, namespace string) []registry.CacheProbe {
	plan := make([]registry.CacheProbe, 0, groups*4)
	for g := 0; g < groups; g++ {
		for _, phase := range CacheGroupPhases(g) {
			branch := "warm"
			if phase == "cold" {
				branch = "cold"
			}
			plan = append(plan, registry.CacheProbe{
				Group:  g,
				Phase:  phase,
				Branch: branch,
				Prompt: CacheGroupPrompt(namespace, format, g, branch),
			})
		}
	}
	return plan
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/cases -run 'TestCacheGroup|TestCacheNamespace'`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/registry/registry.go internal/cases/cache_groups.go internal/cases/cache_groups_test.go
git commit -m "feat(cache): add group plan, probe types and input contract enum" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 2: Usage presence helper, CacheTurn presence fields, session upgrades incl. responses

**Files:**
- Modify: `internal/httpx/httpx.go`, `internal/httpx/httpx_test.go`
- Modify: `internal/registry/registry.go` (`CacheTurn` new fields; keep `PromptTokens` until Task 4)
- Modify: `internal/chat/cache.go`, `internal/chat/cache_test.go`
- Modify: `internal/messages/cache.go`, `internal/messages/cache_test.go`
- Modify: `internal/responses/client.go` (`Usage.InputTokensDetails`)
- Create: `internal/responses/cache.go`, `internal/responses/cache_test.go`
- Modify: `internal/responses/cases.go` (`Format.Cache`)
- Modify: `internal/cmd/cmd_test.go` (responses cache mock + all-formats expectations)

**Interfaces:**
- Consumes: existing `CacheCase`/`CacheTurn`.
- Produces:
  - `httpx.JSONPathPresent(raw []byte, path ...string) bool`
  - `registry.CacheTurn` gains `InputTokens int`, `HitObserved bool`, `InputObserved bool` (PromptTokens kept for Task 4)
  - `responses.Usage.InputTokensDetails *InputTokensDetails{CachedTokens int}`
  - `responses.CacheCase` (`responses:cache`) + `responses.Format().Cache`

- [ ] **Step 1: Write the failing tests**

In `internal/httpx/httpx_test.go` add:

```go
func TestJSONPathPresent(t *testing.T) {
	raw := []byte(`{"usage":{"prompt_tokens_details":{"cached_tokens":0},"cache_read_input_tokens":0}}`)
	if !JSONPathPresent(raw, "usage", "prompt_tokens_details", "cached_tokens") {
		t.Error("nested key with zero value must be present")
	}
	if !JSONPathPresent(raw, "usage", "cache_read_input_tokens") {
		t.Error("top-level key with zero value must be present")
	}
	if JSONPathPresent(raw, "usage", "prompt_cache_hit_tokens") {
		t.Error("absent key must not be present")
	}
	if JSONPathPresent(raw, "usage", "prompt_tokens_details", "missing") {
		t.Error("absent nested key must not be present")
	}
	if JSONPathPresent([]byte("not json"), "usage") {
		t.Error("non-JSON input must not be present")
	}
}
```

In `internal/chat/cache_test.go` add:

```go
func TestCacheSessionPresenceFlags(t *testing.T) {
	turns := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turns++
		w.Header().Set("Content-Type", "application/json")
		switch turns {
		case 1: // zero value present: observed
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5000,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":0}}}`)
		case 2: // hit field absent: missing
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5030,"completion_tokens":20}}`)
		default: // DeepSeek-style zero present: observed
			io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5060,"completion_tokens":20,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":5060}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	got := (&CacheCase{client: client}).RunSession(context.Background(), "m", 3, nil)
	if len(got) != 3 {
		t.Fatalf("got %d turns, want 3", len(got))
	}
	if !got[0].HitObserved || got[0].Cached != 0 || got[0].InputTokens != 5000 || !got[0].InputObserved {
		t.Errorf("turn 1 = %+v, want observed zero hit with input 5000", got[0])
	}
	if got[1].HitObserved || got[1].InputObserved != true {
		t.Errorf("turn 2 = %+v, want HitObserved=false InputObserved=true", got[1])
	}
	if !got[2].HitObserved {
		t.Errorf("turn 3 = %+v, want DeepSeek-style zero field observed", got[2])
	}
}
```

In `internal/messages/cache_test.go` add:

```go
func TestCacheSessionPresenceFlags(t *testing.T) {
	turns := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turns++
		w.Header().Set("Content-Type", "application/json")
		switch turns {
		case 1:
			io.WriteString(w, `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":5000,"output_tokens":20,"cache_read_input_tokens":0,"cache_creation_input_tokens":5000}}`)
		default:
			io.WriteString(w, `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":60,"output_tokens":20}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	got := (&CacheCase{client: client}).RunSession(context.Background(), "m", 2, nil)
	if !got[0].HitObserved || !got[0].InputObserved || got[0].InputTokens != 5000 {
		t.Errorf("turn 1 = %+v, want observed hit/input with raw input 5000", got[0])
	}
	if got[1].HitObserved {
		t.Errorf("turn 2 = %+v, want HitObserved=false when cache_read field absent", got[1])
	}
	if !got[1].InputObserved || got[1].InputTokens != 60 {
		t.Errorf("turn 2 = %+v, want InputObserved=true raw input 60", got[1])
	}
}
```

Create `internal/responses/cache_test.go`:

```go
package responses

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/cases"
)

func TestResponsesCacheSession(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		requests = append(requests, &req)
		turn := len(requests)
		if req.Stream {
			t.Errorf("turn %d: request.Stream = true, want false", turn)
		}
		if req.Instructions == nil || *req.Instructions != cases.CacheSystemPrompt {
			t.Errorf("turn %d: instructions mismatch", turn)
		}
		if len(req.Tools) != len(cases.CacheTools) {
			t.Errorf("turn %d: tools = %d, want %d", turn, len(req.Tools), len(cases.CacheTools))
		}
		var items []json.RawMessage
		b, _ := json.Marshal(req.Input)
		if err := json.Unmarshal(b, &items); err != nil {
			t.Errorf("turn %d: input is not an item array: %v", turn, err)
		}
		if want := 2*turn - 1; len(items) != want {
			t.Errorf("turn %d: %d input items, want %d", turn, len(items), want)
		}
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5000,"output_tokens":20}}`)
		} else {
			io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5030,"output_tokens":20,"input_tokens_details":{"cached_tokens":4970}}}`)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	turns := (&CacheCase{client: client}).RunSession(context.Background(), "m", 3, nil)
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	if turns[0].InputTokens != 5000 || turns[0].Cached != 0 || turns[0].HitObserved {
		t.Errorf("turn 1 = %+v, want input 5000 cached 0 HitObserved=false", turns[0])
	}
	if turns[1].InputTokens != 5030 || turns[1].Cached != 4970 || !turns[1].HitObserved || !turns[1].InputObserved {
		t.Errorf("turn 2 = %+v, want input 5030 cached 4970 observed", turns[1])
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/httpx ./internal/chat ./internal/messages ./internal/responses`
Expected: FAIL/compile errors — `JSONPathPresent`, `CacheTurn.InputTokens`/`HitObserved`/`InputObserved`, `responses.CacheCase`, `InputTokensDetails` undefined.

- [ ] **Step 3: Implement the helper, presence fields, and responses cache**

In `internal/httpx/httpx.go` add:

```go
// JSONPathPresent reports whether every key in path exists as a member of the
// nested JSON objects in raw. It returns false for non-object JSON or a
// missing key.
func JSONPathPresent(raw []byte, path ...string) bool {
	if len(path) == 0 {
		return len(raw) > 0
	}
	cur := raw
	for _, key := range path {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(cur, &obj); err != nil {
			return false
		}
		next, ok := obj[key]
		if !ok {
			return false
		}
		cur = next
	}
	return true
}
```

In `internal/registry/registry.go` add to `CacheTurn` (keep `PromptTokens` for now):

```go
	InputTokens   int  // raw provider input tokens (prompt_tokens / input_tokens)
	HitObserved   bool // provider reported a cache-hit field this turn
	InputObserved bool // provider reported an input-token field this turn
```

In `internal/chat/cache.go` (add `llm-api-test/internal/httpx` import): after the usage block set
`turn.InputTokens = res.Usage.PromptTokens` inside the `if res.Usage != nil` block and add
presence checks:

```go
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		turn.InputObserved = httpx.JSONPathPresent(usageRaw, "prompt_tokens")
		turn.HitObserved = httpx.JSONPathPresent(usageRaw, "prompt_tokens_details", "cached_tokens") ||
			httpx.JSONPathPresent(usageRaw, "prompt_cache_hit_tokens")
```

In `internal/messages/cache.go` (add `httpx` import): set `turn.InputTokens = res.Usage.InputTokens`
inside the usage block and add:

```go
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		turn.InputObserved = httpx.JSONPathPresent(usageRaw, "input_tokens")
		turn.HitObserved = httpx.JSONPathPresent(usageRaw, "cache_read_input_tokens")
```

In `internal/responses/client.go`:

```go
// InputTokensDetails reports the cached share of input tokens.
type InputTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
}

type Usage struct {
	InputTokens        int                 `json:"input_tokens"`
	OutputTokens       int                 `json:"output_tokens"`
	InputTokensDetails *InputTokensDetails `json:"input_tokens_details,omitempty"`
}
```

Create `internal/responses/cache.go`:

```go
package responses

import (
	"context"
	"encoding/json"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheCase runs a simulated agent session against the responses API to
// observe prompt-cache behavior end-to-end. The prefix is the stable
// instructions, the tool definitions, and the growing input history.
type CacheCase struct {
	client *Client
}

func (c *CacheCase) ID() string { return "responses:cache" }
func (c *CacheCase) Desc() string {
	return "POST /responses prompt-cache hit rate over a simulated session"
}

func (c *CacheCase) RunSession(ctx context.Context, model string, turns int, progress func(done int)) []registry.CacheTurn {
	instructions := cases.CacheSystemPrompt
	history := make([]json.RawMessage, 0, 2*turns+1)
	result := make([]registry.CacheTurn, 0, turns)
	for i := 0; i < turns && i < len(cases.CacheQuestions); i++ {
		history = append(history, cases.MustJSON(map[string]any{"role": "user", "content": cases.CacheQuestions[i]}))
		maxTokens := 300
		req := &Request{
			Model:           model,
			Instructions:    &instructions,
			Input:           history,
			Tools:           cacheTools(),
			MaxOutputTokens: &maxTokens,
		}
		start := time.Now()
		res, err := c.client.Send(ctx, req)
		if progress != nil {
			progress(i + 1)
		}
		turn := registry.CacheTurn{Turn: i + 1}
		if err != nil {
			turn.Err = err
			return append(result, turn)
		}
		turn.Total = time.Since(start)
		if res.Usage != nil {
			turn.InputTokens = res.Usage.InputTokens
			turn.PromptTokens = res.Usage.InputTokens
			if res.Usage.InputTokensDetails != nil {
				turn.Cached = res.Usage.InputTokensDetails.CachedTokens
			}
		}
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		turn.InputObserved = httpx.JSONPathPresent(usageRaw, "input_tokens")
		turn.HitObserved = httpx.JSONPathPresent(usageRaw, "input_tokens_details", "cached_tokens")
		result = append(result, turn)
		history = append(history, cases.MustJSON(map[string]any{"role": "assistant", "content": res.Content}))
	}
	return result
}

// cacheTools wraps the shared tool schemas in the responses wire format.
func cacheTools() []Tool {
	tools := make([]Tool, len(cases.CacheTools))
	for i, tl := range cases.CacheTools {
		tools[i] = Tool{
			Type:        "function",
			Name:        tl.Name,
			Description: tl.Description,
			Parameters:  cases.MustJSON(tl.Schema),
		}
	}
	return tools
}
```

In `internal/responses/cases.go` add to `Format()`:

```go
		Cache: func(p registry.Params) registry.CacheCase {
			return &CacheCase{client: New(p.Config.BaseURL, p.Config.APIKey, p.Debug, false)} // always non-streamed
		},
```

In `internal/cmd/cmd_test.go`:
- add a responses cache-session branch at the top of `responsesPayload` (before the `len(req.Tools) > 0` case), with a `responsesCacheTurns` counter:

```go
	responsesCacheTurns := 0
	responsesPayload := func(req *responses.Request) payload {
		switch {
		case req.Instructions != nil && len(req.Tools) > 0:
			responsesCacheTurns++
			if responsesCacheTurns == 1 {
				return payload{json: `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5000,"output_tokens":20}}`}
			}
			return payload{json: `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5030,"output_tokens":20,"input_tokens_details":{"cached_tokens":4970}}}`}
```

- Update `TestCacheRun`: `--api-format all --turns 3` now runs three formats; expect ids
  `chat:cache`, `responses:cache`, `messages:cache` and `Verdict: cache observed` count 3.
- Update `TestCacheOutJSON`: expect 3 reports.
- Update `TestCacheFlagValidation`: remove the `--api-format responses` error expectation (responses
  now works); replace with an invalid format check:

```go
	code, out = runRoot(t, "--config", cfg, "cache", "--api-format", "nonsense")
	if code != 2 || !strings.Contains(out, "unknown --api-format") {
		t.Errorf("--api-format nonsense cache: code = %d, want 2 with unknown format\noutput:\n%s", code, out)
	}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/httpx ./internal/chat ./internal/messages ./internal/responses ./internal/cmd`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/httpx/httpx.go internal/httpx/httpx_test.go internal/registry/registry.go internal/chat/cache.go internal/chat/cache_test.go internal/messages/cache.go internal/messages/cache_test.go internal/responses/client.go internal/responses/cache.go internal/responses/cache_test.go internal/responses/cases.go internal/cmd/cmd_test.go
git commit -m "feat(cache): add responses cache session and field presence tracking" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 3: Format group probe cases

**Files:**
- Create: `internal/chat/cache_group.go`, `internal/chat/cache_group_test.go`
- Create: `internal/responses/cache_group.go`, `internal/responses/cache_group_test.go`
- Create: `internal/messages/cache_group.go`, `internal/messages/cache_group_test.go`
- Modify: `internal/chat/cases.go`, `internal/responses/cases.go`, `internal/messages/cases.go` (`CacheGroups`)

**Interfaces:**
- Consumes: `registry.CacheProbe`, `registry.CacheProbeResult`, `registry.CacheGroupCase`, `httpx.JSONPathPresent` (Tasks 1–2).
- Produces: `Format().CacheGroups` for all three formats; `*CacheGroupCase` types with `RunProbe`.

- [ ] **Step 1: Write the failing tests**

Create `internal/chat/cache_group_test.go`:

```go
package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/registry"
)

func TestCacheGroupProbe(t *testing.T) {
	var seen *Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeRequest(t, r)
		writeSSE(w,
			`{"choices":[{"delta":{"content":"CACHE_OK"}}]}`,
			`{"usage":{"prompt_tokens":2000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":1000}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true) // streamed
	res := (&CacheGroupCase{client: client}).RunProbe(context.Background(), "m", registry.CacheProbe{
		Group: 0, Phase: "warm1", Branch: "warm", Prompt: "hello prompt",
	})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if !seen.Stream || seen.StreamOptions == nil || !seen.StreamOptions.IncludeUsage {
		t.Errorf("request stream/usage options = %v/%+v, want streamed with include_usage", seen.Stream, seen.StreamOptions)
	}
	if seen.MaxCompletionTokens == nil || *seen.MaxCompletionTokens != 300 {
		t.Errorf("max_completion_tokens = %v, want 300", seen.MaxCompletionTokens)
	}
	if len(seen.Messages) != 1 || seen.Messages[0].Content != "hello prompt" {
		t.Errorf("messages = %+v, want one user prompt", seen.Messages)
	}
	if res.Content != "CACHE_OK" || res.TTFB <= 0 || res.TTFT <= 0 || res.Total <= 0 {
		t.Errorf("result = %+v, want CACHE_OK with timings", res)
	}
	if res.InputTokens != 2000 || res.Cached != 1000 || !res.HitObserved || !res.InputObserved {
		t.Errorf("usage fields = %+v, want input=2000 cached=1000 observed", res)
	}
}

func TestCacheGroupProbeMissingHitField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"content":"CACHE_OK"}}]}`,
			`{"usage":{"prompt_tokens":2000,"completion_tokens":5}}`,
			"[DONE]",
		)
	}))
	defer server.Close()
	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "cold", Branch: "cold", Prompt: "p"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if res.HitObserved || res.Cached != 0 {
		t.Errorf("result = %+v, want HitObserved=false cached=0", res)
	}
	if !res.InputObserved || res.InputTokens != 2000 {
		t.Errorf("result = %+v, want InputObserved=true input=2000", res)
	}
}

func TestCacheGroupProbeHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		writeSSE(w, `{"error":"boom"}`)
	}))
	defer server.Close()
	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "prewarm", Branch: "warm", Prompt: "p"})
	if res.Err == nil {
		t.Fatal("expected error for HTTP 500")
	}
	if res.HitObserved {
		t.Errorf("failed probe HitObserved = true, want false")
	}
}
```

Create `internal/responses/cache_group_test.go`:

```go
package responses

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/registry"
)

func TestCacheGroupProbe(t *testing.T) {
	var seen *Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeRequest(t, r)
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"CACHE_OK"}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2000,"output_tokens":5,"input_tokens_details":{"cached_tokens":1000}}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "warm1", Branch: "warm", Prompt: "hello prompt"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if seen == nil || !seen.Stream || seen.MaxOutputTokens == nil || *seen.MaxOutputTokens != 300 {
		t.Errorf("request = %+v, want streamed max_output_tokens=300", seen)
	}
	if seen.Input != "hello prompt" {
		t.Errorf("input = %v, want hello prompt", seen.Input)
	}
	if res.Content != "CACHE_OK" || res.TTFB <= 0 || res.TTFT <= 0 || res.Total <= 0 {
		t.Errorf("result = %+v, want CACHE_OK with timings", res)
	}
	if res.InputTokens != 2000 || res.Cached != 1000 || !res.HitObserved || !res.InputObserved {
		t.Errorf("usage fields = %+v, want input=2000 cached=1000 observed", res)
	}
}
```

Create `internal/messages/cache_group_test.go`:

```go
package messages

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/registry"
)

func TestCacheGroupProbe(t *testing.T) {
	var seen *Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeRequest(t, r)
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":1000,"cache_creation_input_tokens":500,"cache_read_input_tokens":1000}}}`,
			`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"CACHE_OK"}}`,
			`{"type":"content_block_stop"}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()

	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "warm1", Branch: "warm", Prompt: "hello prompt"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if seen == nil || !seen.Stream || seen.MaxTokens != 300 {
		t.Errorf("request = %+v, want streamed max_tokens=300", seen)
	}
	if len(seen.Messages) != 1 || seen.Messages[0].CacheControl == nil || seen.Messages[0].CacheControl.Type != "ephemeral" {
		t.Errorf("messages = %+v, want one message with ephemeral cache_control", seen.Messages)
	}
	if res.Content != "CACHE_OK" || res.TTFB <= 0 || res.TTFT <= 0 || res.Total <= 0 {
		t.Errorf("result = %+v, want CACHE_OK with timings", res)
	}
	if res.InputTokens != 1000 || res.Cached != 1000 || res.CacheWrite != 500 || !res.HitObserved || !res.InputObserved {
		t.Errorf("usage fields = %+v, want input=1000 cached=1000 write=500 observed", res)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/chat ./internal/responses ./internal/messages -run TestCacheGroupProbe`
Expected: FAIL (build error: `CacheGroupCase` undefined, `CacheGroups` field missing).

- [ ] **Step 3: Implement the three probe cases and wire `CacheGroups`**

`internal/chat/cache_group.go`:

```go
package chat

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheGroupCase sends streamed chat requests for the groups-design cache
// measurement.
type CacheGroupCase struct {
	client *Client
}

func (c *CacheGroupCase) ID() string   { return "chat:cache-groups" }
func (c *CacheGroupCase) Desc() string { return "POST /v1/chat/completions prompt-cache group probes" }

func (c *CacheGroupCase) RunProbe(ctx context.Context, model string, probe registry.CacheProbe) *registry.CacheProbeResult {
	maxTokens := 300
	req := &Request{
		Model:               model,
		Messages:            []Message{{Role: "user", Content: probe.Prompt}},
		StreamOptions:       &StreamOptions{IncludeUsage: true},
		MaxCompletionTokens: &maxTokens,
	}
	res, err := c.client.Send(ctx, req)
	out := &registry.CacheProbeResult{}
	if res != nil {
		out.TTFB, out.TTFT, out.Total = res.Metrics.TTFB, res.Metrics.TTFT, res.Metrics.Total
		out.Content = res.Content
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		out.InputObserved = httpx.JSONPathPresent(usageRaw, "prompt_tokens")
		out.HitObserved = httpx.JSONPathPresent(usageRaw, "prompt_tokens_details", "cached_tokens") ||
			httpx.JSONPathPresent(usageRaw, "prompt_cache_hit_tokens")
		if res.Usage != nil {
			out.InputTokens = res.Usage.PromptTokens
			out.Cached = res.Usage.cachedTokens()
		}
	}
	out.Err = err
	return out
}
```

`internal/responses/cache_group.go`:

```go
package responses

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheGroupCase sends streamed responses requests for the groups-design
// cache measurement.
type CacheGroupCase struct {
	client *Client
}

func (c *CacheGroupCase) ID() string   { return "responses:cache-groups" }
func (c *CacheGroupCase) Desc() string { return "POST /responses prompt-cache group probes" }

func (c *CacheGroupCase) RunProbe(ctx context.Context, model string, probe registry.CacheProbe) *registry.CacheProbeResult {
	maxTokens := 300
	req := &Request{Model: model, Input: probe.Prompt, MaxOutputTokens: &maxTokens}
	res, err := c.client.Send(ctx, req)
	out := &registry.CacheProbeResult{}
	if res != nil {
		out.TTFB, out.TTFT, out.Total = res.Metrics.TTFB, res.Metrics.TTFT, res.Metrics.Total
		out.Content = res.Content
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		out.InputObserved = httpx.JSONPathPresent(usageRaw, "input_tokens")
		out.HitObserved = httpx.JSONPathPresent(usageRaw, "input_tokens_details", "cached_tokens")
		if res.Usage != nil {
			out.InputTokens = res.Usage.InputTokens
			if res.Usage.InputTokensDetails != nil {
				out.Cached = res.Usage.InputTokensDetails.CachedTokens
			}
		}
	}
	out.Err = err
	return out
}
```

`internal/messages/cache_group.go`:

```go
package messages

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheGroupCase sends streamed messages requests for the groups-design cache
// measurement. The user message carries an ephemeral cache_control breakpoint
// so Anthropic-style endpoints cache the prompt.
type CacheGroupCase struct {
	client *Client
}

func (c *CacheGroupCase) ID() string   { return "messages:cache-groups" }
func (c *CacheGroupCase) Desc() string { return "POST /v1/messages prompt-cache group probes" }

func (c *CacheGroupCase) RunProbe(ctx context.Context, model string, probe registry.CacheProbe) *registry.CacheProbeResult {
	req := &Request{
		Model:     model,
		MaxTokens: 300,
		Messages: []Message{{
			Role:         "user",
			Content:      probe.Prompt,
			CacheControl: &CacheControl{Type: "ephemeral"},
		}},
	}
	res, err := c.client.Send(ctx, req)
	out := &registry.CacheProbeResult{}
	if res != nil {
		out.TTFB, out.TTFT, out.Total = res.Metrics.TTFB, res.Metrics.TTFT, res.Metrics.Total
		out.Content = res.Content
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		out.InputObserved = httpx.JSONPathPresent(usageRaw, "input_tokens")
		out.HitObserved = httpx.JSONPathPresent(usageRaw, "cache_read_input_tokens")
		if res.Usage != nil {
			out.InputTokens = res.Usage.InputTokens
			out.Cached = res.Usage.CacheReadInputTokens
			out.CacheWrite = res.Usage.CacheCreationInputTokens
		}
	}
	out.Err = err
	return out
}
```

Add to each format's `Format()`:

```go
		CacheGroups: func(p registry.Params) registry.CacheGroupCase {
			return &CacheGroupCase{client: New(p.Config.BaseURL, p.Config.APIKey, p.Debug, true)} // always streamed
		},
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/chat ./internal/responses ./internal/messages -run TestCacheGroupProbe`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/chat/cache_group.go internal/chat/cache_group_test.go internal/responses/cache_group.go internal/responses/cache_group_test.go internal/messages/cache_group.go internal/messages/cache_group_test.go internal/chat/cases.go internal/responses/cases.go internal/messages/cases.go
git commit -m "feat(cache): add streamed group probe cases per format" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 4: Session runner contract, removing PromptTokens, session text/JSON

**Files:**
- Modify: `internal/registry/registry.go` (remove `CacheTurn.PromptTokens`)
- Modify: `internal/chat/cache.go`, `internal/messages/cache.go`, `internal/responses/cache.go` (stop setting PromptTokens)
- Modify: `internal/runner/cache.go`, `internal/runner/cache_test.go`
- Modify: `internal/runner/json.go`
- Modify: `internal/cmd/cache.go` (pass contract per format)
- Modify: `internal/cmd/cmd_test.go` (update cache JSON/session expectations)

**Interfaces:**
- Consumes: `CacheTurn{InputTokens, Cached, CacheWrite, HitObserved, InputObserved}` (Task 2), `registry.TotalInputContract` (Task 1).
- Produces:
  - `RunCache(ctx, cc, model, turns int, contract registry.TotalInputContract, progress io.Writer) CacheReport`
  - `CacheReport` fields listed below; `CacheJSONReport`/`CacheJSONTurn` new fields; updated `FormatCacheReport`

- [ ] **Step 1: Write the failing tests**

Rewrite `internal/runner/cache_test.go` helpers and add tests (add the `encoding/json` import for
the JSON assertions). Replace `turn(...)` with:

```go
func turn(n, input, cached, written int, total time.Duration) registry.CacheTurn {
	return registry.CacheTurn{
		Turn: n, InputTokens: input, Cached: cached, CacheWrite: written,
		HitObserved: true, InputObserved: true, Total: total,
	}
}
```

Update existing `TestRunCacheAggregation` calls to pass `registry.ContractInclusive`, and check the new fields:

```go
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 0, 5000, 1200*time.Millisecond),
		turn(2, 5030, 4970, 0, 340*time.Millisecond),
		turn(3, 5060, 5000, 0, 320*time.Millisecond),
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractInclusive, nil)
	...
	if r.SessionHitRate == nil || *r.SessionHitRate < 0.6597 || *r.SessionHitRate > 0.6617 { ... }
	if r.WarmHitRate == nil || *r.WarmHitRate < 0.9871 || *r.WarmHitRate > 0.9891 { ... }
	if r.CachedTokensTotal != 9970 || r.InputTokensTotal != 15090 || r.PromptTokensTotal != 15090 {
		t.Errorf("totals = cached %d input %d prompt %d, want 9970/15090/15090", ...)
	}
	if r.TokenPairs != 3 || r.WarmTokenPairs != 2 { ... }
	if r.HitObserved != 3 || r.HitMissing != 0 || r.WarmObserved != 2 || r.ColdTurnHit { ... }
```

Update `TestRunCacheNoCacheObserved`:

```go
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 0, 0, time.Second),
		turn(2, 5030, 0, 0, 900*time.Millisecond),
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractInclusive, nil)
	if r.Verdict != "no cache observed" { ... }
	if r.RequestLevelHit != 0 || r.WarmHitRate == nil || *r.WarmHitRate != 0 { ... }
```

Update `TestRunCacheInconclusiveOnFirstTurnFailure` / `TestRunCacheObservedDespiteLateFailure` calls to pass
`registry.ContractInclusive`. For `ObservedDespiteLateFailure` turn 3 failed (`Err`), expected `WarmObserved == 1`.

Add new tests:

```go
func TestRunCacheMissingHitFieldsInconclusive(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		{Turn: 1, InputTokens: 5000, InputObserved: true, Total: time.Second},
		{Turn: 2, InputTokens: 5030, InputObserved: true, Total: 900 * time.Millisecond},
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractInclusive, nil)
	if r.HitObserved != 0 || r.HitMissing != 2 || r.WarmObserved != 0 {
		t.Errorf("observed/missing = %d/%d warmObserved=%d, want 0/2/0", r.HitObserved, r.HitMissing, r.WarmObserved)
	}
	if r.SessionHitRate != nil || r.WarmHitRate != nil {
		t.Errorf("rates = %v/%v, want nil when no hit field observed", r.SessionHitRate, r.WarmHitRate)
	}
	if r.TokenPairs != 0 || r.WarmTokenPairs != 0 {
		t.Errorf("pairs = %d/%d, want 0/0", r.TokenPairs, r.WarmTokenPairs)
	}
	if r.Verdict != "inconclusive" {
		t.Errorf("verdict = %q, want inconclusive", r.Verdict)
	}
}

func TestRunCacheTotalInputContract(t *testing.T) {
	messagesTurns := []registry.CacheTurn{
		turn(1, 100, 0, 400, time.Second),
		turn(2, 50, 450, 0, 500*time.Millisecond),
	}
	cc := &stubCacheCase{turns: messagesTurns}

	r := RunCache(context.Background(), cc, "m", 2, registry.ContractUnconfirmed, nil)
	if r.SessionHitRate != nil || r.WarmHitRate != nil || r.TokenPairs != 0 || r.PromptTokensTotal != 0 {
		t.Errorf("unconfirmed: rates=%v/%v pairs=%d promptTotal=%d, want nil/nil/0/0",
			r.SessionHitRate, r.WarmHitRate, r.TokenPairs, r.PromptTokensTotal)
	}
	if r.InputTokensTotal != 150 || r.CachedTokensTotal != 450 {
		t.Errorf("unconfirmed raw totals = %d/%d, want 150/450", r.InputTokensTotal, r.CachedTokensTotal)
	}
	if r.Verdict != "cache observed" {
		t.Errorf("unconfirmed verdict = %q, want cache observed", r.Verdict)
	}

	r = RunCache(context.Background(), cc, "m", 2, registry.ContractExclusive, nil)
	// turn totals: 100+0+400=500 and 50+450+0=500; session=450/1000, warm=450/500.
	if r.TokenPairs != 2 || r.WarmTokenPairs != 1 || r.PromptTokensTotal != 1000 {
		t.Errorf("exclusive pairs/total = %d/%d/%d, want 2/1/1000", r.TokenPairs, r.WarmTokenPairs, r.PromptTokensTotal)
	}
	if r.SessionHitRate == nil || *r.SessionHitRate != 0.45 || r.WarmHitRate == nil || *r.WarmHitRate != 0.9 {
		t.Errorf("exclusive rates = %v/%v, want 0.45/0.9", r.SessionHitRate, r.WarmHitRate)
	}

	inclusive := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 500, 0, 0, time.Second),
		turn(2, 500, 450, 0, 500*time.Millisecond),
	}}
	r = RunCache(context.Background(), inclusive, "m", 2, registry.ContractInclusive, nil)
	if r.SessionHitRate == nil || *r.SessionHitRate != 0.45 || r.WarmHitRate == nil || *r.WarmHitRate != 0.9 {
		t.Errorf("inclusive rates = %v/%v, want 0.45/0.9", r.SessionHitRate, r.WarmHitRate)
	}
}

func TestRunCacheColdTurnHit(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 5000, 100, 0, time.Second),
		turn(2, 5030, 4970, 0, 500*time.Millisecond),
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractInclusive, nil)
	if !r.ColdTurnHit {
		t.Error("ColdTurnHit = false, want true when turn 1 reports cached tokens")
	}
}
```

Update every existing `RunCache(...)` call in `cache_test.go` (including `TestFormatCacheReport`,
`TestCacheJSON`, `TestRunCacheObservedDespiteLateFailure`) to pass
`registry.ContractInclusive` before `nil`/progress.

Update `TestFormatCacheReport` to run with `ContractInclusive` and check new lines:

```go
	for _, want := range []string{
		"stub:cache", "3 turns", "Turn", "read%",
		"Total input contract: inclusive",
		"Session hit rate: 66.1%", "Warm turns: 98.8%",
		"Hit fields: observed 3, missing 0",
		"Cold turn hit: no",
		"Cold 1.2s vs warm p50 340ms", "Verdict: cache observed", "Failed: 0/3",
	} { ... }
```

Add `TestFormatCacheReportUnconfirmedMessages`:

```go
func TestFormatCacheReportUnconfirmedMessages(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 100, 0, 400, time.Second),
		{Turn: 2, InputTokens: 50, Cached: 450, InputObserved: true, HitObserved: true, Total: 500 * time.Millisecond},
		{Turn: 3, InputTokens: 50, InputObserved: true, Total: 400 * time.Millisecond},
	}}
	r := RunCache(context.Background(), cc, "m", 3, registry.ContractUnconfirmed, nil)
	out := FormatCacheReport(r)
	for _, want := range []string{
		"Total input contract: unconfirmed",
		"Token coverage: n/a (messages total_input unconfirmed; pass --messages-total-input exclusive|inclusive)",
		"Hit fields: observed 2, missing 1",
		"Turn  input  cached  written",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "read%") {
		t.Errorf("unconfirmed report must not show derived read%% column:\n%s", out)
	}
}
```

Update `TestCacheJSON` for new fields; assert `Design == "session"`, `TotalInputContract == "inclusive"`,
`j.Turns[1].Miss == 60`, `j.Turns[1].InputTokens == 5030`, `j.Turns[1].PromptTokens == 5030`,
`j.Turns[1].HitObserved`; and add a JSON test for unconfirmed:

```go
func TestCacheJSONUnconfirmedMessages(t *testing.T) {
	cc := &stubCacheCase{turns: []registry.CacheTurn{
		turn(1, 100, 0, 400, time.Second),
		{Turn: 2, InputTokens: 50, Cached: 450, HitObserved: true, InputObserved: true, Total: 500 * time.Millisecond},
	}}
	r := RunCache(context.Background(), cc, "m", 2, registry.ContractUnconfirmed, nil)
	j := r.CacheJSON("m", "http://x", "messages")
	if j.SessionHitRate != nil || j.WarmHitRate != nil {
		t.Errorf("rates = %v/%v, want nil for unconfirmed", j.SessionHitRate, j.WarmHitRate)
	}
	if j.TotalInputContract != "unconfirmed" || j.PromptTokensTotal != 0 {
		t.Errorf("contract/total = %q/%d, want unconfirmed/0", j.TotalInputContract, j.PromptTokensTotal)
	}
	if j.InputTokensTotal != 150 || j.CachedTokensTotal != 450 {
		t.Errorf("raw totals = %d/%d, want 150/450", j.InputTokensTotal, j.CachedTokensTotal)
	}
	if j.Turns[1].PromptTokens != 0 || j.Turns[1].Miss != 0 {
		t.Errorf("turn 2 derived fields = %+v, want omitted/zero", j.Turns[1])
	}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{`"session_token_hit_rate"`, `"warm_token_hit_rate"`, `"prompt_tokens_total"`} {
		if strings.Contains(string(b), absent) {
			t.Errorf("unconfirmed JSON must omit %s: %s", absent, b)
		}
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/runner -run 'TestRunCache|TestFormatCache|TestCacheJSON'`
Expected: FAIL/compile errors — `RunCache` signature, new report fields, removed `PromptTokens`.

- [ ] **Step 3: Implement the session contract aggregation and JSON/text**

In `internal/registry/registry.go`, remove `PromptTokens` from `CacheTurn` and update the comments:

```go
type CacheTurn struct {
	Turn          int
	InputTokens   int  // raw provider input tokens (prompt_tokens / input_tokens)
	Cached        int  // cache-hit tokens reported
	CacheWrite    int  // cache-write tokens reported
	HitObserved   bool // provider reported a cache-hit field this turn
	InputObserved bool // provider reported an input-token field this turn
	Total         time.Duration
	Err           error // non-nil: turn failed, session aborts
}
```

Remove `turn.PromptTokens = ...` assignments from `chat/cache.go`, `messages/cache.go`,
`responses/cache.go` (chat: `turn.InputTokens = ...` remains).

Rewrite `internal/runner/cache.go` `CacheReport`, `RunCache`, `cacheVerdict`, `FormatCacheReport`:

```go
type CacheReport struct {
	CaseID             string
	TotalInputContract registry.TotalInputContract
	Turns              []registry.CacheTurn

	HitObserved    int
	HitMissing     int
	WarmObserved   int
	ColdTurnHit    bool
	TokenPairs     int
	WarmTokenPairs int

	SessionHitRate    *float64
	WarmHitRate       *float64
	RequestLevelHit   float64
	CachedTokensTotal int64
	PairCachedTokens  int64 // Σ Cached over valid pairs (token-rate numerator)
	InputTokensTotal  int64
	PromptTokensTotal int64
	WarmTurns         int
	WarmHits          int
	ColdTotal         time.Duration
	WarmTotalP50      time.Duration
	FailedTurns       int
	Verdict           string
}

// cacheTurnTotal derives the turn's total prompt tokens under contract.
func cacheTurnTotal(t registry.CacheTurn, contract registry.TotalInputContract) (int, bool) {
	if !t.InputObserved {
		return 0, false
	}
	switch contract {
	case registry.ContractInclusive:
		return t.InputTokens, true
	case registry.ContractExclusive:
		if !t.HitObserved {
			return 0, false
		}
		return t.InputTokens + t.Cached + t.CacheWrite, true
	default:
		return 0, false
	}
}

func RunCache(ctx context.Context, cc registry.CacheCase, model string, turns int, contract registry.TotalInputContract, progress io.Writer) CacheReport {
	// ... existing progress ticker unchanged ...
	obs := cc.RunSession(ctx, model, turns, func(n int) { done.Store(int32(n)) })
	// ... clear progress line ...
	r := CacheReport{CaseID: cc.ID(), TotalInputContract: contract, Turns: obs}
	var warmTotals []time.Duration
	var pairCached, pairTotal, warmPairCached, warmPairTotal int64
	for _, t := range obs {
		if t.Err != nil {
			r.FailedTurns++
			continue
		}
		if t.HitObserved {
			r.HitObserved++
			r.CachedTokensTotal += int64(t.Cached)
		} else {
			r.HitMissing++
		}
		if t.InputObserved {
			r.InputTokensTotal += int64(t.InputTokens)
		}
		total, known := cacheTurnTotal(t, contract)
		validPair := known && t.HitObserved && t.InputObserved
		if validPair {
			r.TokenPairs++
			pairCached += int64(t.Cached)
			pairTotal += int64(total)
			r.PairCachedTokens += int64(t.Cached)
			r.PromptTokensTotal += int64(total)
		}
		if t.Turn == 1 {
			r.ColdTotal = t.Total
			r.ColdTurnHit = t.Cached > 0
			continue
		}
		r.WarmTurns++
		warmTotals = append(warmTotals, t.Total)
		if t.HitObserved {
			r.WarmObserved++
			if t.Cached > 0 {
				r.WarmHits++
			}
		}
		if validPair {
			r.WarmTokenPairs++
			warmPairCached += int64(t.Cached)
			warmPairTotal += int64(total)
		}
	}
	if r.WarmTurns > 0 {
		r.WarmTotalP50 = durationSummary(warmTotals).P50
	}
	if r.WarmObserved > 0 {
		r.RequestLevelHit = float64(r.WarmHits) / float64(r.WarmObserved)
	}
	if r.TokenPairs > 0 && pairTotal > 0 {
		rate := float64(pairCached) / float64(pairTotal)
		r.SessionHitRate = &rate
	}
	if r.WarmTokenPairs > 0 && warmPairTotal > 0 {
		rate := float64(warmPairCached) / float64(warmPairTotal)
		r.WarmHitRate = &rate
	}
	r.Verdict = cacheVerdict(r)
	return r
}

func cacheVerdict(r CacheReport) string {
	if r.WarmHits > 0 {
		return "cache observed"
	}
	if r.WarmObserved == 0 {
		return "inconclusive"
	}
	if r.FailedTurns == 0 {
		return "no cache observed"
	}
	return "inconclusive"
}
```

`FormatCacheReport` behavior (strings pinned by tests):
- header `  %s  (%d turns, non-streamed)\n`
- contract line `    Total input contract: %s\n`
- table:
  - known contract: header `    Turn  prompt  cached  written  miss  read%   total\n`; each row:
    prompt = derived total or `-`; cached/written = `-` when `!HitObserved`; miss/read% = `-` when
    not valid pair; total = duration. Keep the existing column renderer for the known case
    (`%-4d %-7s %-7s %-8s %-5s %6s %8s`).
  - unconfirmed contract: header `    Turn  input  cached  written  total\n`; rows show raw
    `InputTokens` (or `-` when `!InputObserved`), cached/written (`-` when `!HitObserved`), total.
- summary:
  - when `r.SessionHitRate != nil`: `    Session hit rate: %.1f%% (cached %d / prompt %d)\n` using
    `r.PairCachedTokens` and `r.PromptTokensTotal` (in `TestRunCacheAggregation`: "Session hit rate:
    66.1% (cached 9970 / prompt 15090)").
  - warm line: if WarmHitRate != nil: `    Warm turns: %.1f%% token-weighted, %d/%d request-level\n`
    (percent, r.WarmHits, r.WarmObserved); else:
    `    Warm turns: %d/%d request-level (hit fields observed)\n` with r.WarmHits, r.WarmObserved.
  - token coverage note when nil:
    - contract unconfirmed: `    Token coverage: n/a (messages total_input unconfirmed; pass --messages-total-input exclusive|inclusive)\n`
    - contract known but no pairs: `    Token coverage: n/a (no turns with hit + input fields observed)\n`
  - `    Hit fields: observed %d, missing %d\n`
  - cold line: `    Cold turn hit: no\n` or `    Cold turn hit: yes (prefix may already be cached from a prior run)\n`
  - `    Cold %s vs warm p50 %s\n` when ColdTotal>0
  - `    Verdict: %s\n`, `    Failed: %d/%d\n`.

In `internal/runner/json.go`, replace cache JSON types/conversion:

```go
type CacheJSONTurn struct {
	Turn          int    `json:"turn"`
	InputTokens   int    `json:"input_tokens"`
	InputObserved bool   `json:"input_observed"`
	PromptTokens  int    `json:"prompt_tokens,omitempty"`
	Cached        int    `json:"cached"`
	CacheWrite    int    `json:"cache_write"`
	HitObserved   bool   `json:"hit_observed"`
	Miss          int    `json:"miss,omitempty"`
	TotalMS       int64  `json:"total_ms"`
	Error         string `json:"error,omitempty"`
}

type CacheJSONReport struct {
	Model             string          `json:"model"`
	BaseURL           string          `json:"base_url"`
	APIFormat         string          `json:"api_format"`
	CaseID            string          `json:"case_id"`
	Design            string          `json:"design"`
	TotalInputContract string         `json:"total_input_contract"`
	Turns             []CacheJSONTurn `json:"turns"`
	SessionHitRate    *float64        `json:"session_token_hit_rate,omitempty"`
	WarmHitRate       *float64        `json:"warm_token_hit_rate,omitempty"`
	RequestLevelHit   float64         `json:"warm_request_hit_rate"`
	HitObserved       int             `json:"hit_observed"`
	HitMissing        int             `json:"hit_missing"`
	WarmObserved      int             `json:"warm_observed"`
	ColdTurnHit       bool            `json:"cold_turn_hit"`
	TokenPairs        int             `json:"token_pairs"`
	WarmTokenPairs    int             `json:"warm_token_pairs"`
	InputTokensTotal  int64           `json:"input_tokens_total"`
	CachedTokensTotal int64           `json:"cached_tokens_total"`
	PromptTokensTotal int64           `json:"prompt_tokens_total,omitempty"`
	ColdTotalMS       int64           `json:"cold_total_ms"`
	WarmTotalP50MS    int64           `json:"warm_total_p50_ms"`
	FailedTurns       int             `json:"failed_turns"`
	Verdict           string          `json:"verdict"`
}
```

`CacheJSON` conversion fills these; for each turn:

```go
		jt := CacheJSONTurn{
			Turn:          t.Turn,
			InputTokens:   t.InputTokens,
			InputObserved: t.InputObserved,
			Cached:        t.Cached,
			CacheWrite:    t.CacheWrite,
			HitObserved:   t.HitObserved,
			TotalMS:       t.Total.Milliseconds(),
		}
		if total, known := cacheTurnTotal(t, r.TotalInputContract); known {
			jt.PromptTokens = total
			if t.HitObserved {
				jt.Miss = total - t.Cached - t.CacheWrite
			}
		}
		if t.Err != nil {
			jt.Error = t.Err.Error()
		}
```

In `internal/cmd/cache.go` update the `RunCache` call to pass a per-format contract (temporary
until Task 6 adds the flag):

```go
			contract := registry.ContractInclusive
			if f.Name == "messages" {
				contract = registry.ContractUnconfirmed
			}
			rep := runner.RunCache(ctx, cc, m, cacheTurns, contract, errOut)
```

Update `internal/cmd/cmd_test.go` `TestCacheOutJSON`: now 3 reports; for `chat`/`responses`
`SessionHitRate` is non-nil (`> 0`), for `messages` it is nil while `Verdict == "cache observed"`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/runner ./internal/chat ./internal/messages ./internal/responses ./internal/cmd`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/registry/registry.go internal/chat/cache.go internal/messages/cache.go internal/responses/cache.go internal/runner/cache.go internal/runner/cache_test.go internal/runner/json.go internal/cmd/cache.go internal/cmd/cmd_test.go
git commit -m "feat(cache): apply total-input contract and presence accounting to sessions" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 5: Groups runner aggregation, text and JSON reports

**Files:**
- Create: `internal/runner/cache_groups.go`, `internal/runner/cache_groups_test.go`
- Modify: `internal/runner/json.go` (groups JSON types) and tests (in `cache_groups_test.go`)

**Interfaces:**
- Consumes: `registry.CacheGroupCase`, `registry.CacheProbeResult` (Tasks 1, 3), `cases.CacheGroupPlan`, `cases.CacheGroupAnswer` (Task 1), `cacheTurnTotal`-style contract helpers (Task 4).
- Produces:
  - `RunCacheGroups(ctx, cc, model, format string, groups int, wait time.Duration, contract registry.TotalInputContract, progress io.Writer) CacheGroupsReport`
  - types `CacheProbeRecord`, `CachePhaseReport`, `CacheGroupsReport`, `FormatCacheGroupsReport`
  - JSON types `CacheGroupsJSONReport`, `CachePhaseJSONReport`, `CacheProbeJSON` and `CacheGroupsReport.CacheGroupsJSON(...)`

- [ ] **Step 1: Write the failing tests**

Create `internal/runner/cache_groups_test.go` with a stub group case:

```go
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/registry"
)

type stubGroupCase struct {
	fn func(probe registry.CacheProbe) *registry.CacheProbeResult
}

func (*stubGroupCase) ID() string   { return "chat:cache-groups" }
func (*stubGroupCase) Desc() string { return "stub groups" }
func (s *stubGroupCase) RunProbe(_ context.Context, _ string, probe registry.CacheProbe) *registry.CacheProbeResult {
	return s.fn(probe)
}

func probeOK(cached int, ttft, total time.Duration) *registry.CacheProbeResult {
	return &registry.CacheProbeResult{
		InputTokens: 1000, Cached: cached, HitObserved: true, InputObserved: true,
		Content: "CACHE_OK", TTFB: ttft / 2, TTFT: ttft, Total: total,
	}
}

func TestRunCacheGroupsAggregation(t *testing.T) {
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		switch p.Phase {
		case "warm1", "warm2":
			return probeOK(980, 200*time.Millisecond, 300*time.Millisecond)
		case "cold":
			return probeOK(0, 1200*time.Millisecond, 1300*time.Millisecond)
		default:
			return probeOK(0, 1100*time.Millisecond, 1200*time.Millisecond)
		}
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "chat", 2, 0, registry.ContractInclusive, nil)
	if r.Groups != 2 || r.IndependentGroups != 2 || r.PairedGroups != 2 {
		t.Errorf("groups = %d/%d/%d, want 2/2/2", r.Groups, r.IndependentGroups, r.PairedGroups)
	}
	if len(r.Phases) != 4 {
		t.Fatalf("phases = %d, want 4", len(r.Phases))
	}
	wantOrder := []string{"prewarm", "warm1", "cold", "warm2"}
	for i, ph := range r.Phases {
		if ph.Phase != wantOrder[i] {
			t.Errorf("phase[%d] = %q, want %q", i, ph.Phase, wantOrder[i])
		}
		if ph.Requests != 2 {
			t.Errorf("phase %s requests = %d, want 2", ph.Phase, ph.Requests)
		}
	}
	warm1 := r.Phases[1]
	if warm1.HitObserved != 2 || warm1.HitMissing != 0 || warm1.HitRequests != 2 {
		t.Errorf("warm1 observed/missing/hits = %d/%d/%d, want 2/0/2", warm1.HitObserved, warm1.HitMissing, warm1.HitRequests)
	}
	if warm1.RequestHitRate != 1.0 || warm1.TokenCoverage == nil || *warm1.TokenCoverage != 0.98 {
		t.Errorf("warm1 rate/coverage = %v/%v, want 1.0/0.98", warm1.RequestHitRate, warm1.TokenCoverage)
	}
	cold := r.Phases[2]
	if cold.HitRequests != 0 || cold.RequestHitRate != 0 {
		t.Errorf("cold hits/rate = %d/%v, want 0/0", cold.HitRequests, cold.RequestHitRate)
	}
	if r.WarmMinusColdTTFT == nil || *r.WarmMinusColdTTFT != -1000*time.Millisecond {
		t.Errorf("WarmMinusColdTTFT = %v, want -1000ms", r.WarmMinusColdTTFT)
	}
	if r.ColdPollution != 0 || r.Failed != 0 || r.AssertionChecked != 8 || r.AssertionPassed != 8 {
		t.Errorf("pollution/failed/assertion = %d/%d/%d/%d", r.ColdPollution, r.Failed, r.AssertionChecked, r.AssertionPassed)
	}
	if r.Verdict != "cache observed" {
		t.Errorf("verdict = %q, want cache observed", r.Verdict)
	}
	out := FormatCacheGroupsReport(r)
	for _, want := range []string{
		"chat:cache-groups", "8 requests", "prewarm", "warm1", "cold", "warm2",
		"Warm-vs-cold TTFT: median -1s over 2/2 paired groups",
		"Cold pollution: 0", "Assertion: 8/8", "Verdict: cache observed", "Failed: 0/8",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
	j := r.CacheGroupsJSON("m", "http://x", "chat")
	if j.Design != "groups" || j.Groups != 2 || len(j.Phases) != 4 || len(j.Probes) != 8 {
		t.Errorf("JSON metadata wrong: %+v", j)
	}
	if j.PairedGroups != 2 || j.WarmMinusColdTTFTMS == nil || *j.WarmMinusColdTTFTMS != -1000 {
		t.Errorf("JSON pairing = %d/%v, want 2/-1000", j.PairedGroups, j.WarmMinusColdTTFTMS)
	}
	if j.Assertion == nil || j.Assertion.Checked != 8 || j.Assertion.Passed != 8 {
		t.Errorf("JSON assertion = %+v", j.Assertion)
	}
}

func TestRunCacheGroupsIncompletePairsAndPollution(t *testing.T) {
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		switch {
		case p.Phase == "cold":
			return probeOK(100, 1200*time.Millisecond, 1300*time.Millisecond) // pollution
		case p.Phase == "warm2":
			res := probeOK(980, 0, 300*time.Millisecond)
			res.HitObserved = false
			return res
		default:
			return probeOK(980, 200*time.Millisecond, 300*time.Millisecond)
		}
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "chat", 1, 0, registry.ContractInclusive, nil)
	if r.PairedGroups != 0 || r.WarmMinusColdTTFT != nil {
		t.Errorf("paired = %d/%v, want 0/nil when a triple member lacks TTFT", r.PairedGroups, r.WarmMinusColdTTFT)
	}
	if r.ColdPollution != 1 {
		t.Errorf("ColdPollution = %d, want 1", r.ColdPollution)
	}
	out := FormatCacheGroupsReport(r)
	if !strings.Contains(out, "Cold pollution: 1") {
		t.Errorf("report missing pollution count:\n%s", out)
	}
}

func TestRunCacheGroupsVerdictAndFailures(t *testing.T) {
	// No warm hit field observed -> inconclusive; a failed probe with partial
	// observations still counts in its phase.
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		switch p.Phase {
		case "warm1":
			res := probeOK(0, 200*time.Millisecond, 300*time.Millisecond)
			res.HitObserved = false
			return res
		case "warm2":
			return &registry.CacheProbeResult{Err: errors.New("boom"), TTFT: 250 * time.Millisecond}
		default:
			return probeOK(0, 1200*time.Millisecond, 1300*time.Millisecond)
		}
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "chat", 1, 0, registry.ContractInclusive, nil)
	if r.Verdict != "inconclusive" {
		t.Errorf("verdict = %q, want inconclusive", r.Verdict)
	}
	if r.Failed != 1 || r.AssertionChecked != 4 || r.AssertionPassed != 3 {
		t.Errorf("failed/assertion = %d/%d/%d, want 1/4/3", r.Failed, r.AssertionChecked, r.AssertionPassed)
	}
	if r.Phases[3].TTFT.P50 != 250*time.Millisecond {
		t.Errorf("warm2 TTFT p50 = %v, want partial failed observation 250ms included", r.Phases[3].TTFT.P50)
	}
}

func TestRunCacheGroupsTokenCoverageContracts(t *testing.T) {
	cc := &stubGroupCase{fn: func(p registry.CacheProbe) *registry.CacheProbeResult {
		res := &registry.CacheProbeResult{
			InputTokens: 100, Cached: 450, CacheWrite: 0, HitObserved: true, InputObserved: true,
			Content: "CACHE_OK", TTFT: 200 * time.Millisecond, Total: 300 * time.Millisecond,
		}
		if p.Phase == "prewarm" {
			res.Cached, res.CacheWrite = 0, 400
		}
		if p.Phase == "cold" {
			res.Cached = 0
		}
		return res
	}}
	r := RunCacheGroups(context.Background(), cc, "m", "messages", 1, 0, registry.ContractUnconfirmed, nil)
	for _, ph := range r.Phases {
		if ph.TokenCoverage != nil || ph.TokenCoveragePairs != 0 {
			t.Errorf("%s coverage = %v/%d, want nil/0 for unconfirmed", ph.Phase, ph.TokenCoverage, ph.TokenCoveragePairs)
		}
	}
	r = RunCacheGroups(context.Background(), cc, "m", "messages", 1, 0, registry.ContractExclusive, nil)
	warm1 := r.Phases[1]
	// 100 + 450 + 0 = 550 total; 450/550.
	if warm1.TokenCoverage == nil || *warm1.TokenCoverage < 0.81 || *warm1.TokenCoverage > 0.82 {
		t.Errorf("exclusive warm1 coverage = %v, want ~0.818", warm1.TokenCoverage)
	}
	b, err := json.Marshal(r.CacheGroupsJSON("m", "http://x", "messages"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"total_input_contract":"exclusive"`) {
		t.Errorf("JSON missing contract: %s", b)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/runner -run TestRunCacheGroups`
Expected: FAIL (build error: `RunCacheGroups`, `CacheGroupsReport`, etc. undefined).

- [ ] **Step 3: Implement the groups runner and JSON**

Create `internal/runner/cache_groups.go`:

```go
package runner

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// CacheProbeRecord is one groups-design probe observation.
type CacheProbeRecord struct {
	Group         int
	Phase         string
	Branch        string
	InputTokens   int
	Cached        int
	CacheWrite    int
	HitObserved   bool
	InputObserved bool
	AssertOK      bool
	TTFB, TTFT, Total time.Duration
	Err           error
}

// CachePhaseReport aggregates one phase across groups.
type CachePhaseReport struct {
	Phase              string
	Requests           int
	HitObserved        int
	HitMissing         int
	HitRequests        int
	RequestHitRate     float64
	TokenCoverage      *float64
	TokenCoveragePairs int
	AssertPassed       int
	TTFB, TTFT, Total  Summary
	ValidTTFB, ValidTTFT, ValidTotal int
}

// CacheGroupsReport is the aggregated outcome of one groups-design run.
type CacheGroupsReport struct {
	CaseID             string
	TotalInputContract registry.TotalInputContract
	Groups             int
	Phases             []CachePhaseReport
	Probes             []CacheProbeRecord
	IndependentGroups  int
	PairedGroups       int
	WarmMinusColdTTFT  *time.Duration
	ColdPollution      int
	Failed             int
	AssertionChecked   int
	AssertionPassed    int
	Verdict            string
	Elapsed            time.Duration
	Started, Finished  time.Time
}
```

Implementation details:
- `cacheProbeTotal(p CacheProbeRecord, contract)` mirrors `cacheTurnTotal` (inclusive needs
  InputObserved; exclusive needs InputObserved + HitObserved; unconfirmed false).
- `RunCacheGroups`: build plan with `cases.CacheGroupPlan(format, groups, cases.CacheNamespace())`;
  progress ticker line `[cache] elapsed %s, %d/%d probes completed`; loop probes sequentially,
  call `cc.RunProbe(ctx, model, probe)`, build `CacheProbeRecord` (AssertOK =
  `res.Err == nil && strings.TrimSpace(res.Content) == cases.CacheGroupAnswer`), append; after a
  `prewarm` probe with `wait > 0`, wait with a timer + `ctx.Done()` (stop the loop if ctx is done);
  after all probes build phase reports in order `prewarm, warm1, cold, warm2` from records with that
  phase:
  - `Requests`, `HitObserved` (count `HitObserved`), `HitMissing = Requests - HitObserved`,
    `HitRequests` (`Cached > 0`), `RequestHitRate` (hits/observed, 0 if observed == 0),
    `TokenCoverage` via pair records (`HitObserved && InputObserved && known contract`) with
    `TokenCoveragePairs`, `AssertPassed`.
  - TTFB/TTFT/Total summaries + valid counts over records with `> 0` (including failed partials).
- pairing via map `recordsByGroupPhase[group][phase]`; iterate groups; if warm1/cold/warm2 exist and
  all `TTFT > 0`: delta = `(warm1.TTFT + warm2.TTFT)/2 - cold.TTFT`; `medianDurationSigned`.
- `ColdPollution` count cold records with `Cached > 0`; `Failed` count records `Err != nil`;
  `AssertionChecked = len(probes)`, `AssertionPassed` count assert OK; verdict: warm record
  (`warm1`/`warm2`) with `Cached > 0` → `cache observed`; else any warm record `HitObserved` →
  `no cache observed`; else `inconclusive`.
- `FormatCacheGroupsReport(r)` renders the text format from the spec; key lines:
  - header `  %s  (%d groups x 4 phases = %d requests, streamed)\n`
  - contract line `    Total input contract: %s\n`
  - table header `    Phase    reqs  hit obs/miss  hits  req hit%  token cov  TTFT p50  Total p50\n`
  - one row per phase: phase name, requests, `obs/miss`, hits, `%.1f%%`, coverage `%.1f%%` or `n/a`,
    TTFT p50 (or `-`), Total p50 (or `-`).
  - paired line when `paired_groups > 0`: `    Warm-vs-cold TTFT: median %s over %d/%d paired groups\n`
  - `    Cold pollution: %d\n` (append ` (cold-phase cache hits; treat as pollution)` when >0)
  - `    Assertion: %d/%d\n`, `    Verdict: %s\n`, `    Failed: %d/%d\n`, `    Elapsed: %s\n`.

In `internal/runner/json.go` add:

```go
type CachePhaseJSONReport struct {
	Phase              string     `json:"phase"`
	Requests           int        `json:"requests"`
	HitFieldObserved   int        `json:"hit_field_observed"`
	HitFieldMissing    int        `json:"hit_field_missing"`
	HitRequests        int        `json:"hit_requests"`
	RequestHitRate     float64    `json:"request_hit_rate"`
	TokenCoverage      *float64   `json:"token_coverage,omitempty"`
	TokenCoveragePairs int        `json:"token_coverage_pairs"`
	AssertPassed       int        `json:"assert_passed"`
	Valid              *ValidJSON `json:"valid"`
	TTFB               *StatsJSON `json:"ttfb,omitempty"`
	TTFT               *StatsJSON `json:"ttft,omitempty"`
	Total              StatsJSON  `json:"total"`
}

type CacheProbeJSON struct {
	Group         int    `json:"group"`
	Phase         string `json:"phase"`
	Branch        string `json:"branch"`
	InputTokens   int    `json:"input_tokens"`
	Cached        int    `json:"cached"`
	CacheWrite    int    `json:"cache_write"`
	HitObserved   bool   `json:"hit_observed"`
	InputObserved bool   `json:"input_observed"`
	AssertOK      bool   `json:"assert_ok"`
	TTFBMS        int64  `json:"ttfb_ms,omitempty"`
	TTFTMS        int64  `json:"ttft_ms,omitempty"`
	TotalMS       int64  `json:"total_ms"`
	Error         string `json:"error,omitempty"`
}

type CacheGroupsJSONReport struct {
	Model               string                 `json:"model"`
	BaseURL             string                 `json:"base_url"`
	APIFormat           string                 `json:"api_format"`
	CaseID              string                 `json:"case_id"`
	Design              string                 `json:"design"`
	Groups              int                    `json:"groups"`
	TotalInputContract  string                 `json:"total_input_contract"`
	Phases              []CachePhaseJSONReport `json:"phases"`
	Probes              []CacheProbeJSON       `json:"probes"`
	IndependentGroups   int                    `json:"independent_groups"`
	PairedGroups        int                    `json:"paired_groups"`
	WarmMinusColdTTFTMS *int64                 `json:"warm_minus_cold_ttft_ms,omitempty"`
	ColdPollution       int                    `json:"cold_pollution"`
	Assertion           *AssertionJSON         `json:"assertion,omitempty"`
	Failed              int                    `json:"failed"`
	Verdict             string                 `json:"verdict"`
	ElapsedMS           int64                  `json:"elapsed_ms"`
}

func (r CacheGroupsReport) CacheGroupsJSON(model, baseURL, apiFormat string) CacheGroupsJSONReport
```

Conversion: phases map valid counts, stats (TTFB/TTFT/Total always present since streamed), probes
list, `Design: "groups"`, `WarmMinusColdTTFTMS` ms int64 pointer (signed, omitted when nil),
`Assertion: &AssertionJSON{Checked, Passed}`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/runner -run 'TestRunCacheGroups|TestCacheGroupsJSON'`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/runner/cache_groups.go internal/runner/cache_groups_test.go internal/runner/json.go
git commit -m "feat(cache): aggregate and report groups-design cache probes" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 6: CLI cache design switch, validation, timeout, mock and e2e tests

**Files:**
- Modify: `internal/cmd/cache.go`
- Modify: `internal/cmd/cmd_test.go`

**Interfaces:**
- Consumes: `runner.RunCache` with contract (Task 4), `runner.RunCacheGroups` (Task 5), `Format.CacheGroups` (Task 3), `Format.Cache` responses (Task 2).
- Produces: `cache --design session|groups`, `--groups`, `--cache-wait`, `--messages-total-input`; `cacheTimeout(...)`; updated output/JSON writing; mock groups support.

- [ ] **Step 1: Write the failing tests**

In `internal/cmd/cmd_test.go` add a groups-capable mock helper and e2e tests. Extend `apiMockHandler` with a
shared `probePrefixes := map[string]bool{}` and helper:

```go
	probeCounts := map[string]bool{}
	probeCached := func(prompt string) (cached, write int, ok bool) {
		if !strings.Contains(prompt, "Return exactly CACHE_OK.") {
			return 0, 0, false
		}
		prefix := strings.SplitN(prompt, "\n", 2)[0]
		if probeCounts[prefix] {
			return 1000, 0, true
		}
		probeCounts[prefix] = true
		return 0, 500, true
	}
```

Add a branch at the top of `chatPayload` for probes (before the scenario branch):

```go
		if len(req.Messages) > 0 {
			if cached, _, ok := probeCached(req.Messages[0].Content); ok {
				ev, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "CACHE_OK"}}}})
				usage, _ := json.Marshal(map[string]any{
					"prompt_tokens": 2000 + cached, "completion_tokens": 5,
					"prompt_tokens_details": map[string]any{"cached_tokens": cached},
				})
				return payload{
					events: []string{string(ev), `{"choices":[],"usage":` + string(usage) + `}`, "[DONE]"},
					json:   `{"choices":[{"message":{"content":"CACHE_OK"}}],"usage":` + string(usage) + `}`,
				}
			}
		}
```

Add a branch at the top of `responsesPayload`:

```go
		if s, ok := req.Input.(string); ok {
			if cached, _, ok := probeCached(s); ok {
				ev, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": "CACHE_OK"})
				usage := map[string]any{"input_tokens": 2000 + cached, "output_tokens": 5,
					"input_tokens_details": map[string]any{"cached_tokens": cached}}
				comp, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{
					"status": "completed", "usage": usage,
				}})
				js, _ := json.Marshal(map[string]any{
					"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": "CACHE_OK"}}}},
					"status": "completed", "usage": usage,
				})
				return payload{events: []string{string(ev), string(comp), "[DONE]"}, json: string(js)}
			}
		}
```

Add a branch at the top of `messagesPayload`:

```go
		if len(req.Messages) > 0 {
			if s, ok := req.Messages[0].Content.(string); ok {
				if cached, write, ok := probeCached(s); ok {
					usage := map[string]any{"input_tokens": 1000, "cache_creation_input_tokens": write, "cache_read_input_tokens": cached}
					start, _ := json.Marshal(map[string]any{"type": "message_start", "message": map[string]any{"usage": usage}})
					delta, _ := json.Marshal(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "CACHE_OK"}})
					done, _ := json.Marshal(map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}, "usage": map[string]any{"output_tokens": 5}})
					js, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": "CACHE_OK"}},
						"stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 1000, "output_tokens": 5,
							"cache_creation_input_tokens": write, "cache_read_input_tokens": cached}})
					return payload{events: []string{
						string(start),
						`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
						string(delta),
						`{"type":"content_block_stop"}`,
						string(done),
						`{"type":"message_stop"}`,
					}, json: string(js)}
				}
			}
		}
```

Then add tests:

```go
func TestCacheDesignValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"unknown design", []string{"cache", "--design", "nope"}, "unknown --design"},
		{"session no-stream", []string{"--no-stream", "cache"}, "--no-stream does not apply to cache: sessions are always non-streamed"},
		{"groups no-stream", []string{"--no-stream", "cache", "--design", "groups"}, "--no-stream does not apply to cache --design groups"},
		{"session groups flag", []string{"cache", "--groups", "2"}, "--groups applies only to --design groups"},
		{"session wait flag", []string{"cache", "--cache-wait", "1s"}, "--cache-wait applies only to --design groups"},
		{"groups turns flag", []string{"cache", "--design", "groups", "--turns", "3"}, "--turns applies only to --design session"},
		{"groups range", []string{"cache", "--design", "groups", "--groups", "0"}, "groups must be between"},
		{"groups max", []string{"cache", "--design", "groups", "--groups", "51"}, "groups must be between"},
		{"wait negative", []string{"cache", "--design", "groups", "--cache-wait", "-1s"}, "cache-wait must be >= 0"},
		{"messages contract", []string{"cache", "--messages-total-input", "nope"}, "unknown --messages-total-input"},
	}
	for _, tc := range cases {
		args := append([]string{"--config", cfg}, tc.args...)
		code, out := runRoot(t, args...)
		if code != 2 || !strings.Contains(out, tc.want) {
			t.Errorf("%s: code = %d, want 2 containing %q\noutput:\n%s", tc.name, code, tc.want, out)
		}
	}
}

func TestCacheGroupsRun(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "groups.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--groups", "2", "--cache-wait", "0s")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"design=groups  groups=2  cache_wait=0s",
		"chat:cache-groups", "8 requests",
		"Warm-vs-cold TTFT: median", "Cold pollution: 0",
		"Assertion: 8/8", "Verdict: cache observed", "Failed: 0/8",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 1 {
		t.Fatalf("got %d reports, want 1", len(reports))
	}
	r := reports[0]
	if r.Design != "groups" || r.Groups != 2 || len(r.Phases) != 4 || len(r.Probes) != 8 {
		t.Errorf("report metadata wrong: %+v", r)
	}
	if r.PairedGroups != 2 || r.WarmMinusColdTTFTMS == nil {
		t.Errorf("paired/median = %d/%v, want 2 and a median", r.PairedGroups, r.WarmMinusColdTTFTMS)
	}
	if r.Assertion == nil || r.Assertion.Checked != 8 || r.Assertion.Passed != 8 {
		t.Errorf("Assertion = %+v, want 8/8", r.Assertion)
	}
	warm1 := r.Phases[1]
	if warm1.Phase != "warm1" || warm1.HitFieldObserved != 2 || warm1.HitRequests != 2 || warm1.TokenCoverage == nil {
		t.Errorf("warm1 phase = %+v, want 2 observed hits and coverage", warm1)
	}
	if r.Phases[2].HitRequests != 0 {
		t.Errorf("cold hits = %d, want 0", r.Phases[2].HitRequests)
	}
}
```

Add `TestCacheGroupsAllFormats`:

```go
func TestCacheGroupsAllFormats(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "groups-all.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--api-format", "all", "--groups", "1", "--cache-wait", "0s")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, id := range []string{"chat:cache-groups", "responses:cache-groups", "messages:cache-groups"} {
		if !strings.Contains(out, id) {
			t.Errorf("output missing %q\noutput:\n%s", id, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d reports, want 3", len(reports))
	}
	for _, r := range reports {
		if len(r.Probes) != 4 || r.Verdict != "cache observed" {
			t.Errorf("report %s probes/verdict = %d/%q", r.APIFormat, len(r.Probes), r.Verdict)
		}
		if r.APIFormat == "messages" {
			if r.TotalInputContract != "unconfirmed" {
				t.Errorf("messages contract = %q, want unconfirmed", r.TotalInputContract)
			}
			if r.Phases[1].TokenCoverage != nil {
				t.Errorf("messages warm1 coverage = %v, want nil for unconfirmed", r.Phases[1].TokenCoverage)
			}
		}
	}
}
```

Add `TestCacheGroupsAssertionFailure`, `TestCacheGroupsProbeFailureContinues`,
`TestCacheSessionMessagesContract`, `TestCacheTimeoutScales`:

```go
func TestCacheGroupsAssertionFailure(t *testing.T) {
	server := httptest.NewServer(wrongAnswerHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "wrong-groups.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--groups", "1", "--cache-wait", "0s")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Assertion: 0/4") {
		t.Errorf("output missing Assertion: 0/4\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	r := reports[0]
	if r.Failed != 0 || r.Assertion == nil || r.Assertion.Checked != 4 || r.Assertion.Passed != 0 {
		t.Errorf("failed/assertion = %d/%+v, want 0/checked=4 passed=0", r.Failed, r.Assertion)
	}
}

func TestCacheGroupsProbeFailureContinues(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":"boom"}`)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "fail-groups.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--groups", "1", "--cache-wait", "0s")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if calls != 4 {
		t.Errorf("server calls = %d, want 4 (failed probes continue)", calls)
	}
	if !strings.Contains(out, "Failed: 4/4") {
		t.Errorf("output missing Failed: 4/4\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if reports[0].Failed != 4 || len(reports[0].Probes) != 4 {
		t.Errorf("failed/probes = %d/%d, want 4/4", reports[0].Failed, len(reports[0].Probes))
	}
}

func TestCacheSessionMessagesContract(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outDefault := filepath.Join(t.TempDir(), "messages-default.json")
	outExclusive := filepath.Join(t.TempDir(), "messages-exclusive.json")

	code, out := runRoot(t, "--config", cfg, "-o", outDefault, "cache",
		"--api-format", "messages", "--turns", "3")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"Total input contract: unconfirmed",
		"Token coverage: n/a (messages total_input unconfirmed; pass --messages-total-input exclusive|inclusive)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default output missing %q\noutput:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outDefault)
	if err != nil {
		t.Fatal(err)
	}
	var defReports []runner.CacheJSONReport
	if err := json.Unmarshal(data, &defReports); err != nil {
		t.Fatalf("parse default report: %v\n%s", err, data)
	}
	if defReports[0].TotalInputContract != "unconfirmed" || defReports[0].SessionHitRate != nil {
		t.Errorf("default report contract/rate = %q/%v", defReports[0].TotalInputContract, defReports[0].SessionHitRate)
	}

	code, out = runRoot(t, "--config", cfg, "-o", outExclusive, "cache",
		"--api-format", "messages", "--turns", "3", "--messages-total-input", "exclusive")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Total input contract: exclusive") {
		t.Errorf("exclusive output missing contract line\noutput:\n%s", out)
	}
	data, err = os.ReadFile(outExclusive)
	if err != nil {
		t.Fatal(err)
	}
	var exReports []runner.CacheJSONReport
	if err := json.Unmarshal(data, &exReports); err != nil {
		t.Fatalf("parse exclusive report: %v\n%s", err, data)
	}
	if exReports[0].TotalInputContract != "exclusive" || exReports[0].SessionHitRate == nil {
		t.Errorf("exclusive report contract/rate = %q/%v, want exclusive with a rate", exReports[0].TotalInputContract, exReports[0].SessionHitRate)
	}
}

func TestCacheTimeoutScales(t *testing.T) {
	if got := cacheTimeout("session", 1, 1, 8, 8, 3*time.Second); got != 8*120*time.Second {
		t.Errorf("session timeout = %v, want 16m", got)
	}
	if got := cacheTimeout("session", 1, 1, 1, 8, 0); got != 10*time.Minute {
		t.Errorf("session floor = %v, want 10m", got)
	}
	// 3 formats x 1 model x 2 groups x 4 probes = 24 requests + 6 waits.
	want := 24*120*time.Second + 6*3*time.Second
	if got := cacheTimeout("groups", 3, 1, 8, 2, 3*time.Second); got != want {
		t.Errorf("groups timeout = %v, want %v", got, want)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./... -run 'TestCacheDesignValidation|TestCacheGroups|TestCacheSessionMessagesContract|TestCacheTimeoutScales'`
Expected: FAIL — new flags unknown, `cacheTimeout` undefined, groups runner not called.

- [ ] **Step 3: Implement the CLI cache command and mock**

Rewrite `internal/cmd/cache.go`:

```go
var (
	cacheTurns                int
	cacheGroups               int
	cacheWait                 time.Duration
	cacheMessagesTotalInput   string
)

func newCacheCmd() *cobra.Command {
	var apiFormat, design string
	cmd := &cobra.Command{
		Use:   "cache",
		Short: "Run cache hit-rate tests (session or groups design)",
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runCache(cmd, apiFormat, design)
			return nil
		},
	}
	cmd.Flags().StringVar(&apiFormat, "api-format", "chat", "API format to test: all, chat, responses, messages")
	cmd.Flags().StringVar(&design, "design", "session", "cache design: session or groups")
	cmd.Flags().IntVar(&cacheTurns, "turns", 8, fmt.Sprintf("session turns (2-%d, session design)", len(cases.CacheQuestions)))
	cmd.Flags().IntVar(&cacheGroups, "groups", 8, "groups per format (1-50, groups design)")
	cmd.Flags().DurationVar(&cacheWait, "cache-wait", 3*time.Second, "wait after each prewarm probe (groups design)")
	cmd.Flags().StringVar(&cacheMessagesTotalInput, "messages-total-input", "unconfirmed", "messages total-input contract: unconfirmed, exclusive, or inclusive")
	return cmd
}
```

Validation in `runCache` (order pinned):

- design value: session | groups else exit 2 `unknown --design %q (want session or groups)`.
- `--no-stream`:
  - session: `--no-stream does not apply to cache: sessions are always non-streamed`
  - groups: `--no-stream does not apply to cache --design groups: group probes are always streamed`
- wrong-design explicit flags:
  - session + `cmd.Flags().Changed("groups")` → `--groups applies only to --design groups`
  - session + `cmd.Flags().Changed("cache-wait")` → `--cache-wait applies only to --design groups`
  - groups + `cmd.Flags().Changed("turns")` → `--turns applies only to --design session`
- ranges: session turns 2..len(CacheQuestions) else `turns must be between 2 and %d`; groups 1..50
  else `groups must be between 1 and 50`; cacheWait >= 0 else `cache-wait must be >= 0`.
- messages contract value: unconfirmed | exclusive | inclusive else
  `unknown --messages-total-input %q (want unconfirmed, exclusive, or inclusive)`.

Helpers:

```go
func cacheContractFor(format, messagesSetting string) registry.TotalInputContract {
	if format != "messages" {
		return registry.ContractInclusive
	}
	return registry.TotalInputContract(messagesSetting)
}

// cacheTimeout returns the context budget for a cache command.
func cacheTimeout(design string, formats, models, turns, groups int, wait time.Duration) time.Duration {
	var t time.Duration
	if design == "groups" {
		requests := formats * models * groups * 4
		t = time.Duration(requests)*120*time.Second + time.Duration(formats*models*groups)*wait
	} else {
		t = time.Duration(formats*models*turns) * 120 * time.Second
	}
	if t < 10*time.Minute {
		t = 10 * time.Minute
	}
	return t
}
```

Run loop:
- for each format: session uses `f.Cache(p)` (all formats now non-nil; keep nil guard for safety),
  groups uses `f.CacheGroups(p)`.
- header lines:
  - session unchanged: `base_url: %s  model: %s\n` + `turns=%d\n\n`
  - groups: `base_url: %s  model: %s\n` + `design=groups  groups=%d  cache_wait=%s\n\n`
- session: `rep := runner.RunCache(ctx, cc, m, cacheTurns, cacheContractFor(f.Name, cacheMessagesTotalInput), errOut)`; append `rep.CacheJSON(m, cfg.BaseURL, f.Name)`; print `FormatCacheReport`; `if rep.FailedTurns > 0 { code = 1 }`.
- groups: `rep := runner.RunCacheGroups(ctx, cc, m, f.Name, cacheGroups, cacheWait, cacheContractFor(f.Name, cacheMessagesTotalInput), errOut)`; append `rep.CacheGroupsJSON(...)`; print `FormatCacheGroupsReport`; `if rep.Failed > 0 || rep.AssertionPassed < rep.AssertionChecked { code = 1 }`.
- JSON output: `var jsonReports []any`; `runner.WriteJSON(outPath, jsonReports)`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./... -run 'TestCacheDesignValidation|TestCacheGroups|TestCacheSessionMessagesContract|TestCacheTimeoutScales'`
Expected: PASS.

Also run the existing cache tests (`TestCacheRun`, `TestCacheOutJSON`, `TestCacheFlagValidation`,
`TestCacheDefaultsToChatFormat`) and fix expectations: all-formats now includes responses; the flag
validation test uses the removed responses error case.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/cmd/cache.go internal/cmd/cmd_test.go
git commit -m "feat(cmd): add cache groups design, contract flag and validation" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 7: `--reasoning-effort` on cache

**Files:**
- Modify: `internal/chat/cache.go`, `internal/chat/cache_group.go`, `internal/chat/cases.go`
- Modify: `internal/responses/cache.go`, `internal/responses/cache_group.go`, `internal/responses/cases.go`
- Modify: `internal/messages/cache.go`, `internal/messages/cache_group.go`, `internal/messages/cases.go`
- Modify: `internal/cmd/cache.go`, `internal/cmd/cmd_test.go`
- Tests: per-format cache tests (`cache_test.go` / `cache_group_test.go`)

**Interfaces:**
- Consumes: `registry.Params.ReasoningEffort` (existing).
- Produces: cache session/probe requests honour `--reasoning-effort` (chat `reasoning_effort`, responses `reasoning.effort`, messages `none` → `thinking: {"type":"disabled"}`).

- [ ] **Step 1: Write the failing tests**

Add to each format's cache test (same pattern; adjust request checks):

Chat (`internal/chat/cache_test.go`):

```go
func TestCacheReasoningEffort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.ReasoningEffort != "none" {
			t.Errorf("reasoning_effort = %q, want none", req.ReasoningEffort)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	defer server.Close()
	bc := Format().Cache(registry.Params{Config: &config.Config{BaseURL: server.URL, APIKey: "k"}, ReasoningEffort: "none"})
	if turns := bc.RunSession(context.Background(), "m", 1, nil); len(turns) != 1 || turns[0].Err != nil {
		t.Fatalf("session failed: %+v", turns)
	}
}
```

Messages (`internal/messages/cache_test.go`): assert `req.Thinking != nil && req.Thinking.Type == "disabled"` for
`ReasoningEffort: "none"`, and `req.Thinking == nil` for `"high"` (table test), using
`Format().Cache(registry.Params{...})`.

Responses (`internal/responses/cache_test.go`): assert `req.Reasoning != nil && req.Reasoning.Effort == "none"`
for `ReasoningEffort: "none"` using `Format().Cache(registry.Params{...})`.

Probe tests: add one per format in `cache_group_test.go` asserting the same field on the probe request
(construct the probe case via `Format().CacheGroups(registry.Params{... ReasoningEffort: "none"})` and
check the captured request in the handler). Add the `config`/`registry` imports to the test files as
needed.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/chat ./internal/messages ./internal/responses -run TestCacheReasoningEffort`
Expected: FAIL — reasoning fields not set on cache requests.

- [ ] **Step 3: Implement the reasoning-effort plumbing**

- Chat: add `reasoningEffort string` to `CacheCase` and `CacheGroupCase`; set
  `req.ReasoningEffort = c.reasoningEffort` in both session and probe requests; update
  `chat/cases.go` `Cache`/`CacheGroups` closures to pass `p.ReasoningEffort`.
- Responses: add `reasoningEffort string` to `CacheCase` and `CacheGroupCase`; if non-empty set
  `req.Reasoning = &Reasoning{Effort: c.reasoningEffort}`; update closures.
- Messages: add `reasoningEffort string` to `CacheCase` and `CacheGroupCase`; if
  `c.reasoningEffort == "none"` set `req.Thinking = &Thinking{Type: "disabled"}`; update closures.
- `internal/cmd/cache.go`: add `--reasoning-effort` flag, store in a package var, set
  `registry.Params{..., ReasoningEffort: cacheReasoningEffort}`; update flag help.

Add a cmd e2e test `TestCacheReasoningEffortFlag`: a chat handler that decodes requests and fails the
test if `reasoning_effort != "none"`, run `cache --turns 2 --reasoning-effort none`; verify exit 0.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/chat ./internal/messages ./internal/responses -run TestCacheReasoningEffort`
Expected: PASS.

- [ ] **Step 5: Verify and commit**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

```bash
git add internal/chat/cache.go internal/chat/cache_group.go internal/chat/cases.go internal/responses/cache.go internal/responses/cache_group.go internal/responses/cases.go internal/messages/cache.go internal/messages/cache_group.go internal/messages/cases.go internal/chat/cache_test.go internal/chat/cache_group_test.go internal/responses/cache_test.go internal/responses/cache_group_test.go internal/messages/cache_test.go internal/messages/cache_group_test.go internal/cmd/cache.go internal/cmd/cmd_test.go
git commit -m "feat(cache): support --reasoning-effort on cache requests" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```

---

### Task 8: Documentation

**Files:**
- Modify: `README.md`
- Modify: `docs/design.md`
- Modify: `.claude/skills/llm-api-test/SKILL.md`

**Interfaces:**
- Consumes: all behavior from Tasks 1–7.
- Produces: user-facing docs for both designs, flags, contracts, pollution, paired TTFT, reasoning
  effort.

- [ ] **Step 1: Update `README.md`**

- "What each test measures & costs" cache row: mention `--design groups` (8 groups × 4 phases per
  format = 32 requests; 96 across 3 formats; streamed) and the session default.
- Cache section: add `--design groups` docs (mechanics table/phases, flags `--groups`, `--cache-wait`,
  sample output, verdict rules, pollution flag, paired TTFT delta, token coverage contract and
  `--messages-total-input` default `unconfirmed`); document responses support; session missing-field
  behavior and `Total input contract` output; `--reasoning-effort` note (`none` recommended to
  disable thinking as in the reference package); `--no-stream` rejected per design.

- [ ] **Step 2: Update `docs/design.md`**

- Cache section: replace/extend with group plan/prompt layout, probe interfaces, phase stats,
  contract math (inclusive/exclusive/unconfirmed), pairing/pollution/verdict, session contract
  changes, JSON schemas for both reports, flags/validation/timeout, reasoning-effort mapping.

- [ ] **Step 3: Update `.claude/skills/llm-api-test/SKILL.md`**

- Cache section: examples for both designs (`cache --design groups --api-format all --reasoning-effort none`;
  `cache --api-format messages --messages-total-input exclusive`), cost row for groups, reading
  results (observed vs missing fields, contract/unconfirmed `n/a`, pollution, paired TTFT), and
  differences vs the reference package (session default, explicit `--reasoning-effort none`,
  nearest-rank timing summaries).

- [ ] **Step 4: Verify**

Run: `make verify && make test`
Expected: 0 lint issues; all packages pass.

- [ ] **Step 5: Commit**

```bash
git add README.md docs/design.md .claude/skills/llm-api-test/SKILL.md
git commit -m "docs: document cache groups design, contracts and reasoning effort" -m "Co-Authored-By: Claude Code <noreply@anthropic.com>"
```
