package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

type stubSanityCase struct {
	fn func(model, prompt string) *registry.SanityResult
}

func (s *stubSanityCase) RunSanity(ctx context.Context, model, prompt string) *registry.SanityResult {
	return s.fn(model, prompt)
}

func TestRunSanityVerdicts(t *testing.T) {
	qs := cases.SanityQuestions()[:3]
	sc := &stubSanityCase{fn: func(model, prompt string) *registry.SanityResult {
		switch prompt {
		case qs[0].Prompt:
			return &registry.SanityResult{Content: " " + qs[0].Expected + "\n", Exchange: registry.Exchange{HTTPStatus: 200, Raw: `{"ok":true}`}}
		case qs[1].Prompt:
			return &registry.SanityResult{Content: "wrong", Exchange: registry.Exchange{HTTPStatus: 200, Raw: `{"ok":false}`}}
		default:
			return &registry.SanityResult{Err: errors.New("HTTP 500: boom"), Exchange: registry.Exchange{HTTPStatus: 500}}
		}
	}}
	res := RunSanity(context.Background(), sc, "m", qs)
	if len(res) != 3 {
		t.Fatalf("got %d results, want 3", len(res))
	}
	if res[0].Verdict != "PASS" || res[0].Actual != qs[0].Expected {
		t.Errorf("result 0 = %+v, want PASS with trimmed actual", res[0])
	}
	if res[1].Verdict != "FAIL" || !strings.Contains(res[1].Detail, "expected") || res[1].Actual != "wrong" {
		t.Errorf("result 1 = %+v, want FAIL with expected/got detail", res[1])
	}
	if res[2].Verdict != "FAIL" || !strings.Contains(res[2].Detail, "HTTP 500") || res[2].Exchange.HTTPStatus != 500 {
		t.Errorf("result 2 = %+v, want FAIL with error and exchange", res[2])
	}
}

func TestBuildSanityJSON(t *testing.T) {
	qs := cases.SanityQuestions()
	results := make([]SanityCaseResult, len(qs))
	for i, q := range qs {
		v := "PASS"
		if i == 4 {
			v = "FAIL"
		}
		results[i] = SanityCaseResult{
			Question: q,
			Verdict:  v,
			Actual:   q.Expected,
			Detail:   "",
			Exchange: registry.Exchange{HTTPStatus: 200, Raw: "{}"},
		}
	}
	rep := BuildSanityJSON("m", "http://base", "chat", results)
	if rep.Model != "m" || rep.BaseURL != "http://base" || rep.APIFormat != "chat" || rep.Suite != SanitySuite {
		t.Errorf("report identity = %+v", rep)
	}
	if rep.Passed != 17 || rep.Total != 18 || rep.Support {
		t.Errorf("passed/total/support = %d/%d/%v, want 17/18/false", rep.Passed, rep.Total, rep.Support)
	}
	if len(rep.Domains) != 6 || rep.Domains[0].Domain != "arithmetic" || rep.Domains[0].Passed+rep.Domains[0].Total == 0 {
		t.Errorf("domains = %+v", rep.Domains)
	}
	if len(rep.Cases) != 18 || rep.Cases[4].Verdict != "FAIL" || len(rep.Cases[4].Evidence) != 1 {
		t.Errorf("cases = %+v", rep.Cases[4])
	}
	if len(rep.Cases[0].Evidence) != 1 || rep.Cases[0].Evidence[0].HTTPStatus != 200 {
		t.Errorf("case 0 evidence = %+v", rep.Cases[0].Evidence)
	}
}
