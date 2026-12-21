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

func TestReasoningScenario(t *testing.T) {
	sc := ReasoningScenario()
	if sc.Name != "reasoning" {
		t.Fatalf("ReasoningScenario().Name = %q, want reasoning", sc.Name)
	}
	got, ok := ScenarioByName("reasoning")
	if !ok || got.Name != "reasoning" {
		t.Fatalf("ScenarioByName(reasoning) = %q, %v; want found", got.Name, ok)
	}
	for _, s := range Scenarios() {
		if s.Name == "reasoning" {
			t.Error("Scenarios()/--scenario all must not include the reasoning scenario")
		}
	}
	p0, p1 := sc.Prompt(0), sc.Prompt(1)
	if p0 == p1 {
		t.Error("reasoning prompts for n=0 and n=1 must differ")
	}
	if !strings.Contains(p0, "Reasoning sample 00") || !strings.Contains(p1, "Reasoning sample 01") {
		t.Errorf("reasoning prompts missing sample index: %q / %q", p0, p1)
	}
	if !sc.Check(0, "26216") || !sc.Check(1, "30919") {
		t.Error("reasoning.Check must accept the pinned answers for n=0 and n=1")
	}
	if !sc.Check(0, "  26216\n") {
		t.Error("reasoning.Check must accept surrounding whitespace")
	}
	if sc.Check(0, "26217") || sc.Check(1, "26216") {
		t.Error("reasoning.Check must reject wrong or stale answers")
	}
}
