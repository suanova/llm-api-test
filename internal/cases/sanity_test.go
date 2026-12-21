package cases

import (
	"encoding/json"
	"strings"
	"testing"
)

func sanityByID(t *testing.T, id string) SanityQuestion {
	t.Helper()
	for _, q := range SanityQuestions() {
		if q.ID == id {
			return q
		}
	}
	t.Fatalf("question %q not found", id)
	return SanityQuestion{}
}

func TestSanityQuestionSet(t *testing.T) {
	qs := SanityQuestions()
	if len(qs) != 18 {
		t.Fatalf("got %d questions, want 18", len(qs))
	}
	domains := []string{"arithmetic", "logic", "code", "sql", "extraction", "instruction"}
	counts := map[string]int{}
	ids := map[string]bool{}
	prompts := map[string]bool{}
	for _, q := range qs {
		counts[q.Domain]++
		if ids[q.ID] {
			t.Errorf("duplicate ID %q", q.ID)
		}
		ids[q.ID] = true
		if prompts[q.Prompt] {
			t.Errorf("duplicate prompt %q", q.Prompt)
		}
		prompts[q.Prompt] = true
		if q.Prompt == "" || q.Expected == "" {
			t.Errorf("question %s has empty prompt or expected", q.ID)
		}
		switch q.Grade {
		case SanityExact:
		case SanityJSON:
			var v any
			if err := json.Unmarshal([]byte(q.Expected), &v); err != nil {
				t.Errorf("question %s JSON expected does not parse: %v", q.ID, err)
			}
		default:
			t.Errorf("question %s has unknown grade %q", q.ID, q.Grade)
		}
	}
	for _, d := range domains {
		if counts[d] != 3 {
			t.Errorf("domain %s has %d questions, want 3", d, counts[d])
		}
	}
	if len(counts) != len(domains) {
		t.Errorf("got %d domains, want %d", len(counts), len(domains))
	}
}

func TestSanityExactCheck(t *testing.T) {
	q := sanityByID(t, "sanity:arithmetic-01")
	if !q.Check("9235") {
		t.Error("exact answer 9235 did not pass")
	}
	if !q.Check("  9235\n") {
		t.Error("exact answer with surrounding whitespace did not pass")
	}
	if q.Check("9235.") || q.Check("The answer is 9235") || q.Check("") {
		t.Error("exact check accepted extra text or empty text")
	}
	c := sanityByID(t, "sanity:logic-02")
	if !c.Check("blue") || c.Check("Blue") {
		t.Error("logic-02 must be case-sensitive lowercase blue")
	}
}

func TestSanityJSONCheck(t *testing.T) {
	q := sanityByID(t, "sanity:extraction-01")
	if !q.Check(`{"id":"R204","active":false,"amount":0}`) {
		t.Error("canonical JSON did not pass")
	}
	if !q.Check(" {\n  \"amount\": 0,\n  \"active\": false,\n  \"id\": \"R204\"\n} ") {
		t.Error("reordered/whitespace JSON did not pass")
	}
	if q.Check(`{"id":"R204","active":false,"amount":0,"extra":1}`) {
		t.Error("JSON with an extra key passed")
	}
	if q.Check(`{"id":"R204","active":"false","amount":0}`) {
		t.Error("JSON with wrong value type passed")
	}
	if q.Check(`not json`) {
		t.Error("non-JSON text passed a JSON question")
	}
}

// TestSanityExpectedValues pins the arithmetic/code/SQL answers that can be
// checked in-process so a prompt edit cannot silently drift from its expected.
func TestSanityExpectedValues(t *testing.T) {
	cases := map[string]string{
		"sanity:arithmetic-01":  "9235",
		"sanity:arithmetic-02":  "1058",
		"sanity:arithmetic-03":  "2523",
		"sanity:code-01":        "14",
		"sanity:code-02":        "3",
		"sanity:code-03":        "dcba",
		"sanity:sql-01":         "2",
		"sanity:sql-02":         "12",
		"sanity:sql-03":         "A",
		"sanity:logic-01":       "SPQR",
		"sanity:logic-02":       "blue",
		"sanity:logic-03":       "YES",
		"sanity:instruction-03": "4-3-2-1",
	}
	for id, want := range cases {
		if got := sanityByID(t, id).Expected; got != want {
			t.Errorf("%s expected = %q, want %q", id, got, want)
		}
	}
	if got := sanityByID(t, "sanity:arithmetic-01").Prompt; !strings.Contains(got, "248*37+59") {
		t.Errorf("arithmetic-01 prompt = %q", got)
	}
}
