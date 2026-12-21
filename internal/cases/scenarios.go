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

// ScenarioByName returns the named scenario. The opt-in reasoning-load
// scenario is addressable by name but is not part of Scenarios()/all.
func ScenarioByName(name string) (Scenario, bool) {
	if name == "reasoning" {
		return ReasoningScenario(), true
	}
	for _, sc := range Scenarios() {
		if sc.Name == name {
			return sc, true
		}
	}
	return Scenario{}, false
}

// ReasoningScenario returns the opt-in reasoning-load workload: a multi-part
// arithmetic problem that invites extended reasoning and has a deterministic
// final answer. It is not included in Scenarios()/--scenario all because it is
// deliberately reasoning-heavy and costs more per sample.
func ReasoningScenario() Scenario {
	return Scenario{Name: "reasoning", Prompt: scenarioReasoningPrompt, Check: checkReasoningAnswer}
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

func scenarioReasoningPrompt(n int) string {
	return fmt.Sprintf(`Reasoning sample %02d. Work through every step carefully before answering.
Part A: compute the sum of every multiple of 3 from 3 through %d inclusive.
Part B: compute the sum of every multiple of 7 from 7 through %d inclusive.
Part C: compute the square of %d.
Combine the parts as (A - B) * 2 + C. Reply with only the final integer.`, n, 300+30*n, 200+30*n, 40+n)
}

func checkReasoningAnswer(n int, content string) bool {
	sumMultiples := func(d, max int) int {
		k := max / d
		return d * k * (k + 1) / 2
	}
	a := sumMultiples(3, 300+30*n)
	b := sumMultiples(7, 200+30*n)
	c := 40 + n
	return strings.TrimSpace(content) == strconv.Itoa((a-b)*2+c*c)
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
