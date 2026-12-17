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
