package cases

import (
	"strings"
	"testing"
	"time"
)

func TestGateTiers(t *testing.T) {
	tiers := GateTiers()
	want := []struct {
		name          string
		lower, upper  int
		p50, p90, p99 time.Duration
	}{
		{"lt6k", 0, 6000, 2 * time.Second, 5 * time.Second, 10 * time.Second},
		{"6-16k", 6000, 16000, 3 * time.Second, 6 * time.Second, 12 * time.Second},
		{"16-32k", 16000, 32000, 4 * time.Second, 8 * time.Second, 15 * time.Second},
		{"32-64k", 32000, 64000, 6 * time.Second, 12 * time.Second, 20 * time.Second},
		{"64-128k", 64000, 128000, 10 * time.Second, 20 * time.Second, 35 * time.Second},
		{"128-256k", 128000, 256000, 20 * time.Second, 35 * time.Second, 60 * time.Second},
	}
	if len(tiers) != len(want) {
		t.Fatalf("got %d tiers, want %d", len(tiers), len(want))
	}
	for i, w := range want {
		got := tiers[i]
		if got.Name != w.name || got.LowerTokens != w.lower || got.UpperTokens != w.upper ||
			got.P50Limit != w.p50 || got.P90Limit != w.p90 || got.P99Limit != w.p99 {
			t.Errorf("tier %d = %+v, want %+v", i, got, w)
		}
		if i > 0 && got.LowerTokens != tiers[i-1].UpperTokens {
			t.Errorf("tier %s lower %d does not meet previous upper %d", got.Name, got.LowerTokens, tiers[i-1].UpperTokens)
		}
	}
}

func TestGateTierByName(t *testing.T) {
	got, ok := GateTierByName("16-32k")
	if !ok || got.UpperTokens != 32000 {
		t.Errorf("GateTierByName(16-32k) = %+v, %v", got, ok)
	}
	if _, ok := GateTierByName("nope"); ok {
		t.Error("GateTierByName(nope) reported ok")
	}
}

func TestGateSuffixUniqueAndBounded(t *testing.T) {
	a, b := GateSuffix(0), GateSuffix(1)
	if a == b {
		t.Fatal("GateSuffix(0) == GateSuffix(1)")
	}
	if !strings.Contains(a, "000000") || !strings.Contains(b, "000001") {
		t.Errorf("suffix missing padded sequence: %q / %q", a, b)
	}
	words := len(strings.Fields(a))
	if tokens := (words*4 + 2) / 3; tokens > 300 {
		t.Errorf("suffix estimated %d tokens, want <= 300", tokens)
	}
}

func TestGatePrefixDeterministicAndSized(t *testing.T) {
	for _, sample := range []int{5400, 14400, 28800, 57600, 115200, 230400} {
		prefix := GatePrefix(sample)
		if prefix != GatePrefix(sample) {
			t.Fatalf("GatePrefix(%d) is not deterministic", sample)
		}
		total := len(strings.Fields(prefix)) + len(strings.Fields(GateSuffix(0)))
		est := (total*4 + 2) / 3
		if est < sample*9/10 || est > sample*11/10 {
			t.Errorf("GatePrefix(%d) estimate %d tokens, want within ±10%%", sample, est)
		}
	}
	if len(GatePrefix(14400)) <= len(GatePrefix(5400)) {
		t.Error("larger target does not produce a larger prefix")
	}
}

func TestGatePromptText(t *testing.T) {
	got := GatePromptText("pre", "suf")
	if got != "pre\nsuf" {
		t.Errorf("GatePromptText = %q, want pre\\nsuf", got)
	}
}
