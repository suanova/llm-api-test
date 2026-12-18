package cmd

import (
	"testing"

	"llm-api-test/internal/config"
	"llm-api-test/internal/registry"
)

func countProbes(sel map[string][]registry.CompatCase) int {
	n := 0
	for _, cases := range sel {
		for _, cs := range cases {
			if cs.Intent() == registry.IntentProbe {
				n++
			}
		}
	}
	return n
}

func TestFilterProbes(t *testing.T) {
	p := registry.Params{Config: &config.Config{BaseURL: "http://mock", APIKey: "k"}}
	all := map[string][]registry.CompatCase{}
	for _, f := range formats {
		all[f.Name] = f.Cases(p)
	}

	// Default run (no args) drops probe cases.
	sel, err := selectTests(all, nil)
	if err != nil {
		t.Fatal(err)
	}
	filtered := filterProbes(sel, false, nil)
	if got := countProbes(filtered); got != 0 {
		t.Errorf("default run probes = %d, want 0", got)
	}
	if len(filtered["chat"]) != 11 {
		t.Errorf("default chat cases = %d, want 11", len(filtered["chat"]))
	}

	// Explicit ID keeps that probe only.
	args := []string{"chat:probe-temperature-0"}
	sel, err = selectTests(all, args)
	if err != nil {
		t.Fatal(err)
	}
	filtered = filterProbes(sel, false, args)
	if got := countProbes(filtered); got != 1 {
		t.Errorf("explicit id probes = %d, want 1", got)
	}
	if len(filtered["chat"]) != 1 || filtered["chat"][0].ID() != "chat:probe-temperature-0" {
		t.Errorf("explicit id selection = %+v, want chat:probe-temperature-0", filtered["chat"])
	}

	// Bare probe name keeps matching probes in every format.
	args = []string{"probe-temperature-0"}
	sel, err = selectTests(all, args)
	if err != nil {
		t.Fatal(err)
	}
	filtered = filterProbes(sel, false, args)
	if got := countProbes(filtered); got != 3 {
		t.Errorf("bare probe-name probes = %d, want 3", got)
	}

	// Format namespace without --profile drops probes.
	args = []string{"chat"}
	sel, err = selectTests(all, args)
	if err != nil {
		t.Fatal(err)
	}
	filtered = filterProbes(sel, false, args)
	if got := countProbes(filtered); got != 0 {
		t.Errorf("format namespace probes = %d, want 0", got)
	}
	if len(filtered["chat"]) != 11 {
		t.Errorf("format namespace chat cases = %d, want 11", len(filtered["chat"]))
	}

	// With a profile (keepProbes) every probe is kept.
	sel, err = selectTests(all, nil)
	if err != nil {
		t.Fatal(err)
	}
	kept := filterProbes(sel, true, nil)
	if got := countProbes(kept); got != 154 {
		t.Errorf("keepProbes probes = %d, want 154", got)
	}
	if len(kept["chat"]) != 67 {
		t.Errorf("keepProbes chat cases = %d, want 67", len(kept["chat"]))
	}
}
