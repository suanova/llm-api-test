package runner

import (
	"context"
	"fmt"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// SanitySuite names the frozen quality-sanity question set.
const SanitySuite = "sanity-v1"

// SanityCaseResult is one quality-sanity question's outcome for one
// format/model.
type SanityCaseResult struct {
	Question cases.SanityQuestion
	Verdict  string // PASS | FAIL
	Detail   string
	Actual   string
	Exchange registry.Exchange
}

// RunSanity runs every question against one format client, one at a time.
func RunSanity(ctx context.Context, sc registry.SanityCase, model string, qs []cases.SanityQuestion) []SanityCaseResult {
	out := make([]SanityCaseResult, 0, len(qs))
	for _, q := range qs {
		res := sc.RunSanity(ctx, model, q.Prompt)
		r := SanityCaseResult{Question: q, Verdict: "FAIL"}
		if res == nil {
			r.Detail = "no result"
			out = append(out, r)
			continue
		}
		r.Exchange = res.Exchange
		r.Actual = strings.TrimSpace(res.Content)
		if res.Err != nil {
			r.Detail = res.Err.Error()
			out = append(out, r)
			continue
		}
		if q.Check(res.Content) {
			r.Verdict = "PASS"
		} else {
			r.Detail = fmt.Sprintf("expected %q, got %q", q.Expected, httpx.Truncate(r.Actual, 200))
		}
		out = append(out, r)
	}
	return out
}
