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
