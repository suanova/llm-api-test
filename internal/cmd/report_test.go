package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportCommand(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "compat.json")
	data := `[{"model":"m1","base_url":"https://example.com/v1","api_format":"chat","stream":true,"support":false,"cases":[{"id":"chat:basic","name":"basic","intent":"positive","verdict":"FAIL","support":false,"detail":"boom"}]}]`
	if err := os.WriteFile(input, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "pkg")
	code, out := runRoot(t, "report", "--out-dir", outDir, "--supplier", "Acme", "--channel", "main", input)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "wrote ") || !strings.Contains(out, "1 rows") {
		t.Errorf("output = %q, want wrote summary", out)
	}
	for _, name := range []string{"scorecard.json", "report.md", "decision-record.md", "diffs.csv", "evidence.zip", "evidence.zip.sha256", filepath.Join("evidence", "manifest.json")} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
}

func TestReportCommandErrors(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "compat.json")
	if err := os.WriteFile(input, []byte(`[{"model":"m1","api_format":"chat","stream":true,"cases":[]}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "pkg")

	code, out := runRoot(t, "report", input)
	if code != 2 || !strings.Contains(out, "--out-dir is required") {
		t.Errorf("missing out-dir: code=%d output=%q", code, out)
	}
	code, out = runRoot(t, "report", "--out-dir", outDir)
	if code != 2 || !strings.Contains(out, "at least one report") {
		t.Errorf("missing inputs: code=%d output=%q", code, out)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out = runRoot(t, "report", "--out-dir", outDir, input)
	if code != 2 || !strings.Contains(out, "already exists") {
		t.Errorf("existing out-dir: code=%d output=%q", code, out)
	}
}
