package runner

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"llm-api-test/internal/registry"
)

func TestProgressLine(t *testing.T) {
	got := progressLine(3*time.Second, 1, 4)
	want := "[benchmark] elapsed 3s, 1/4 requests completed"
	if got != want {
		t.Errorf("progressLine = %q, want %q", got, want)
	}
}

// RunBenchmark derives the input-token rate from the run's wall clock and
// keeps one sample per request for the JSON report.
func TestRunBenchmarkInputRateAndSamples(t *testing.T) {
	bc := fakeBenchmarkCase{}
	r := RunBenchmark(context.Background(), bc, "m", staticPrompt("pong"), 2, 3, nil)
	if r.InputTokens != 60 { // 6 requests x 10 prompt tokens
		t.Errorf("InputTokens = %d, want 60", r.InputTokens)
	}
	if r.InputTokensPerSec <= 0 {
		t.Errorf("InputTokensPerSec = %v, want > 0", r.InputTokensPerSec)
	}
	if len(r.Samples) != 6 {
		t.Errorf("Samples = %d, want 6", len(r.Samples))
	}
}

// The throughput text report must surface the usage-derived figures the
// vendor comparison needs: input tok/s and observed cache reads.
func TestFormatBenchmarkReportRates(t *testing.T) {
	r := BenchmarkReport{
		CaseID: "chat:benchmark", Mode: "throughput", Stream: true, TotalRequests: 9,
		InputTokens: 9000, CachedTokens: 7200, CacheHitRate: 0.8, InputTokensPerSec: 1234.5,
	}
	out := FormatBenchmarkReport(r)
	if !strings.Contains(out, "Input:") || !strings.Contains(out, "1234.5 tok/s") {
		t.Errorf("report missing input rate:\n%s", out)
	}
	if !strings.Contains(out, "Cache:") || !strings.Contains(out, "7200/9000") {
		t.Errorf("report missing cache line:\n%s", out)
	}
}

// staticPrompt adapts a fixed prompt to the per-request prompt source.
func staticPrompt(s string) func() registry.BenchmarkPrompt {
	return func() registry.BenchmarkPrompt { return registry.BenchmarkPrompt{Text: s} }
}

// RunBenchmark asks the prompt source once per request: a salted run gives
// every request its own prefix while plain runs reuse one shared prompt.
func TestRunBenchmarkPromptSourcePerRequest(t *testing.T) {
	bc := &promptRecordingCase{}
	var n atomic.Int64
	promptOf := func() registry.BenchmarkPrompt {
		return registry.BenchmarkPrompt{Text: fmt.Sprintf("prompt-%d", n.Add(1))}
	}
	RunBenchmark(context.Background(), bc, "m", promptOf, 2, 3, nil)
	if got := bc.count(); got != 6 {
		t.Errorf("requests reaching the case = %d, want 6", got)
	}
	if got := bc.distinct(); got != 6 {
		t.Errorf("distinct prompts = %d, want 6", got)
	}
}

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

// promptRecordingCase records every prompt its Run receives.
type promptRecordingCase struct {
	mu      sync.Mutex
	prompts []string
}

func (*promptRecordingCase) ID() string   { return "fake:prompt" }
func (*promptRecordingCase) Desc() string { return "fake" }

func (c *promptRecordingCase) Run(ctx context.Context, model, prompt string) *registry.Metrics {
	c.mu.Lock()
	c.prompts = append(c.prompts, prompt)
	c.mu.Unlock()
	return &registry.Metrics{PromptTokens: 10, CompletionTokens: 5}
}

func (c *promptRecordingCase) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.prompts)
}

func (c *promptRecordingCase) distinct() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	for _, p := range c.prompts {
		seen[p] = true
	}
	return len(seen)
}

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
