package cmd

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llm-api-test/internal/profile"
	"llm-api-test/internal/runner"
)

// generateProfile runs the profile subcommand against cfg and returns the
// generated profile path (reviewed gate still empty).
func generateProfile(t *testing.T, cfg string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "profile.yaml")
	if code, output := runRoot(t, "--config", cfg, "-o", out, "profile"); code != 0 {
		t.Fatalf("profile generation exit code = %d\n%s", code, output)
	}
	return out
}

// reviewProfile marks a generated profile reviewed and saves it back.
func reviewProfile(t *testing.T, path string) *profile.Profile {
	t.Helper()
	p, err := profile.Load(path)
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}
	p.Reviewed = "2026-12-17"
	if err := profile.Save(path, p); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	return p
}

func TestCompatibilityProfileMatch(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	profPath := generateProfile(t, cfg)
	reviewProfile(t, profPath)
	reportPath := filepath.Join(t.TempDir(), "report.json")

	code, out := runRoot(t, "--config", cfg, "compatibility", "--profile", profPath, "-o", reportPath)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "profile: m1 (reviewed 2026-12-17)") {
		t.Errorf("output missing profile header line:\n%s", out)
	}
	if strings.Contains(out, "warning: profile model") {
		t.Errorf("matching profile run printed mismatch warning:\n%s", out)
	}
	data, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CompatJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v", err)
	}
	total, probeCases := 0, 0
	for _, r := range reports {
		if r.Profile == nil || r.Profile.Model != "m1" || r.Profile.Reviewed != "2026-12-17" ||
			r.Profile.Source != "baseline-snapshot" || r.Profile.Generated == "" {
			t.Errorf("report %s profile metadata = %+v", r.APIFormat, r.Profile)
		}
		for _, c := range r.Cases {
			total++
			if c.Verdict != "PASS" || !c.Support {
				t.Errorf("case %s verdict/support = %q/%v, want PASS/true", c.ID, c.Verdict, c.Support)
			}
			if c.Intent == "probe" {
				probeCases++
			}
		}
	}
	if total != 261 {
		t.Errorf("total cases = %d, want 261 (53 + 208 probes)", total)
	}
	if probeCases != 208 {
		t.Errorf("probe cases = %d, want 208", probeCases)
	}
}

func TestCompatibilityProfileModelWarning(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	profPath := generateProfile(t, cfg)
	reviewProfile(t, profPath)
	supplierCfg := writeModelsConfig(t, t.TempDir(), server.URL, "supplier-deploy")

	code, out := runRoot(t, "--config", supplierCfg, "compatibility", "--profile", profPath)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "warning: profile model m1 does not match configured model supplier-deploy") {
		t.Errorf("output missing model mismatch warning:\n%s", out)
	}
	if !lineHas(out, "chat:probe-temperature-2", "PASS") {
		t.Errorf("probe cases did not run/pass with warning:\n%s", out)
	}
}

func TestCompatibilityProfileUnreviewed(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	profPath := generateProfile(t, cfg)

	code, out := runRoot(t, "--config", cfg, "compatibility", "--profile", profPath)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "is not reviewed") {
		t.Errorf("output missing review gate message:\n%s", out)
	}
}

func TestCompatibilityProfileMismatch(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	profPath := generateProfile(t, cfg)
	p, err := profile.Load(profPath)
	if err != nil {
		t.Fatal(err)
	}
	obs := p.Probes["chat:probe-temperature-0"]
	obs.Outcome = profile.OutcomeRejected
	obs.HTTPStatus = 400
	p.Probes["chat:probe-temperature-0"] = obs
	p.Reviewed = "2026-12-17"
	if err := profile.Save(profPath, p); err != nil {
		t.Fatal(err)
	}

	code, out := runRoot(t, "--config", cfg, "compatibility", "--profile", profPath, "chat:probe-temperature-0")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "FAIL") || !strings.Contains(out, "profile rejected, got accepted") {
		t.Errorf("output missing mismatch verdict:\n%s", out)
	}
}

func TestCompatibilityProfileMissingProbe(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	profPath := filepath.Join(t.TempDir(), "partial.yaml")
	p := &profile.Profile{
		Version:   profile.Version,
		Model:     "m1",
		Source:    "baseline-snapshot",
		Generated: "2026-12-17T00:00:00Z",
		Reviewed:  "2026-12-17",
		Probes: map[string]profile.ProbeObservation{
			"chat:probe-top_p-0": {Outcome: profile.OutcomeAccepted, HTTPStatus: 200},
		},
	}
	if err := profile.Save(profPath, p); err != nil {
		t.Fatal(err)
	}

	code, out := runRoot(t, "--config", cfg, "compatibility", "--profile", profPath, "chat:probe-temperature-0")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "NOT_RUN") || !strings.Contains(out, "probe not in profile") {
		t.Errorf("output missing NOT_RUN probe:\n%s", out)
	}
}

func TestCompatibilityOldProfileProbeNotRun(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	profPath := filepath.Join(t.TempDir(), "old.yaml")
	p := &profile.Profile{
		Version:   profile.Version,
		Model:     "m1",
		Source:    "baseline-snapshot",
		Generated: "2026-12-18T00:00:00Z",
		Reviewed:  "2026-12-18",
		Probes: map[string]profile.ProbeObservation{
			"chat:probe-max-tokens-0": {Outcome: profile.OutcomeAccepted, HTTPStatus: 200},
		},
	}
	if err := profile.Save(profPath, p); err != nil {
		t.Fatal(err)
	}

	code, out := runRoot(t, "--config", cfg, "compatibility", "--profile", profPath, "chat:probe-max-completion-tokens-0")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "NOT_RUN") || !strings.Contains(out, "probe not in profile") {
		t.Errorf("output missing NOT_RUN probe:\n%s", out)
	}
	if strings.Contains(out, "FAIL") {
		t.Errorf("old profile should not produce FAIL:\n%s", out)
	}
}

func TestCompatibilityProbeObservationWithoutProfile(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "compatibility", "chat:probe-temperature-0")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "INCONCLUSIVE") || !strings.Contains(out, "observed accepted") {
		t.Errorf("output missing observation verdict:\n%s", out)
	}

	reportPath := filepath.Join(t.TempDir(), "report.json")
	if code, out := runRoot(t, "--config", cfg, "-o", reportPath, "compatibility", "chat:probe-temperature-0"); code != 1 {
		t.Fatalf("report run exit code = %d, want 1\n%s", code, out)
	}
	data, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CompatJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v", err)
	}
	if len(reports) != 1 || len(reports[0].Cases) != 1 {
		t.Fatalf("reports/cases = %d/%d, want 1/1", len(reports), len(reports[0].Cases))
	}
	c := reports[0].Cases[0]
	if c.Verdict != "INCONCLUSIVE" || len(c.Evidence) == 0 || c.Evidence[0].HTTPStatus != 200 {
		t.Errorf("case = %+v, want INCONCLUSIVE with HTTP 200 evidence", c)
	}
}

func TestCompatibilityDefaultExcludesProbes(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "compatibility")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, marker := range []string{"chat:probe-", "responses:probe-", "messages:probe-"} {
		if strings.Contains(out, marker) {
			t.Errorf("default compatibility output contains probe %q:\n%s", marker, out)
		}
	}
}
