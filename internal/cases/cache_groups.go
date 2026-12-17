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
