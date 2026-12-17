package cases

import (
	"fmt"
	"slices"

	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

// JudgeProbe judges one probe exchange against a profile. Without a profile
// the probe is observation-only (INCONCLUSIVE, never PASS/FAIL).
func JudgeProbe(p *profile.Profile, id string, ex registry.Exchange) *registry.CompatResult {
	result := func(verdict registry.CompatVerdict, detail string) *registry.CompatResult {
		return &registry.CompatResult{
			Verdict:   verdict,
			Detail:    detail,
			Raw:       ex.Raw,
			Exchanges: []registry.Exchange{ex},
		}
	}
	kind, detail, _, _ := ClassifyExchange(ex)
	if p == nil {
		return result(registry.VerdictInconclusive, fmt.Sprintf("observed %s (%s)", kind, detail))
	}
	obs, ok := p.Probes[id]
	if !ok {
		return result(registry.VerdictNotRun, "probe not in profile")
	}
	switch kind {
	case OutcomeInconclusive:
		return result(registry.VerdictInconclusive, detail)
	case OutcomeUnexpected:
		return result(registry.VerdictFail, fmt.Sprintf("profile %s, got %s", obs.Outcome, detail))
	}
	if kind != obs.Outcome {
		return result(registry.VerdictFail, fmt.Sprintf("profile %s, got %s (%s)", obs.Outcome, kind, detail))
	}
	keys := make([]string, 0, len(obs.Facts))
	for k := range obs.Facts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if got := ex.Facts[k]; got != obs.Facts[k] {
			return result(registry.VerdictFail, fmt.Sprintf("fact %s: profile %s, got %q", k, obs.Facts[k], got))
		}
	}
	return result(registry.VerdictPass, fmt.Sprintf("matches profile: %s (%s)", kind, detail))
}
