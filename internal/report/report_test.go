package report

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/registry"
	"llm-api-test/internal/runner"
)

func writeJSONFile(t *testing.T, dir, name string, v any) string {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDetectKind(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want Kind
	}{
		{"compat", `{"model":"m","api_format":"chat","stream":true,"cases":[]}`, KindCompatibility},
		{"sanity", `{"model":"m","api_format":"chat","suite":"sanity-v1","cases":[],"domains":[]}`, KindSanity},
		{"semantics", `{"model":"m","api_format":"chat","suite":"semantics-v1","facts":{}}`, KindSemantics},
		{"benchmark", `{"model":"m","api_format":"chat","mode":"latency","total_requests":10}`, KindBenchmark},
		{"cache-session", `{"model":"m","api_format":"chat","design":"session","turns":[]}`, KindCacheSession},
		{"cache-groups", `{"model":"m","api_format":"chat","design":"groups","phases":[]}`, KindCacheGroups},
		{"cache-ttl", `{"model":"m","api_format":"chat","design":"ttl","probes":[]}`, KindCacheTTL},
		{"gate", `{"model":"m","api_format":"chat","scenario":"gate","thresholds":{}}`, KindGate},
		{"soak", `{"model":"m","api_format":"chat","interval_ms":1000,"turns":1}`, KindSoak},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := detectKind(json.RawMessage(tc.raw))
			if err != nil {
				t.Fatalf("detectKind error = %v", err)
			}
			if got != tc.want {
				t.Errorf("detectKind = %q, want %q", got, tc.want)
			}
		})
	}
	if _, err := detectKind(json.RawMessage(`{"model":"m"}`)); err == nil {
		t.Error("detectKind(unknown) error = nil, want error")
	}
}

func TestSanitizeJSONBytes(t *testing.T) {
	in := []byte(`{"api_key":"sk-test-secret123","authorization":"Bearer abcdefghij","nested":{"Access_Token":"tok-12345678","prompt_tokens":12},"text":"Bearer abcdefghij and sk-test-secret123","url":"https://user:pass@example.com/v1?api_key=topsecret&x=1"}`)
	out, err := SanitizeJSONBytes(in)
	if err != nil {
		t.Fatalf("SanitizeJSONBytes error = %v", err)
	}
	text := string(out)
	for _, secret := range []string{"sk-test-secret123", "abcdefghij", "tok-12345678", "user:pass", "topsecret"} {
		if strings.Contains(text, secret) {
			t.Errorf("sanitized output leaks %q:\n%s", secret, text)
		}
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	nested := got["nested"].(map[string]any)
	if nested["prompt_tokens"].(float64) != 12 {
		t.Errorf("prompt_tokens = %v, want 12", nested["prompt_tokens"])
	}
	if !strings.Contains(got["text"].(string), "[REDACTED]") {
		t.Errorf("text was not redacted: %v", got["text"])
	}
}

func TestExportDeliverables(t *testing.T) {
	dir := t.TempDir()
	requestWithKey := json.RawMessage(`{"model":"m1","messages":[{"role":"user","content":"ping"}],"api_key":"sk-test-secret123"}`)
	compat := []runner.CompatJSONReport{
		{
			Model:     "m1",
			BaseURL:   "https://api.example.com/v1",
			APIFormat: "chat",
			Stream:    true,
			Support:   false,
			Cases: []runner.CompatJSONCase{
				{ID: "chat:basic", Name: "basic", Intent: "positive", Verdict: "PASS", Support: true,
					Evidence: []registry.Exchange{{HTTPStatus: 200, Request: requestWithKey, Raw: `{"choices":[]}`, Finish: "stop"}}},
				{ID: "chat:multi-tool", Name: "multi-tool", Intent: "positive", Verdict: "FAIL", Detail: "expected exactly two tool calls, got 1",
					Evidence: []registry.Exchange{{HTTPStatus: 200, Request: requestWithKey, Raw: `{"error":"Bearer abcdefghij"}`}}},
				{ID: "chat:prev-fail", Name: "prev-fail", Intent: "positive", Verdict: "FAIL", Detail: "expected rejection, got HTTP 200"},
				{ID: "chat:probe-one", Name: "probe-one", Intent: "probe", Verdict: "FAIL", Detail: "fact x: profile true, got false"},
				{ID: "chat:probe-two", Name: "probe-two", Intent: "probe", Verdict: "PASS", Support: true},
			},
		},
	}
	baseline := []runner.CompatJSONReport{
		{
			Model:     "m1",
			BaseURL:   "https://api.example.com/v1",
			APIFormat: "chat",
			Stream:    true,
			Cases: []runner.CompatJSONCase{
				{ID: "chat:basic", Verdict: "PASS"},
				{ID: "chat:multi-tool", Verdict: "PASS"},
				{ID: "chat:prev-fail", Verdict: "FAIL", Detail: "expected rejection, got HTTP 200"},
				{ID: "chat:probe-one", Verdict: "PASS"},
			},
		},
	}
	sanity := []runner.SanityJSONReport{
		{
			Model:     "m1",
			BaseURL:   "https://api.example.com/v1",
			APIFormat: "chat",
			Suite:     "sanity-v1",
			Support:   false,
			Passed:    1,
			Total:     2,
			Domains:   []runner.SanityDomainJSON{{Domain: "logic", Passed: 1, Total: 1}, {Domain: "code", Passed: 0, Total: 1}},
			Cases: []runner.SanityJSONCase{
				{ID: "sanity:logic-01", Domain: "logic", Verdict: "PASS"},
				{ID: "sanity:code-01", Domain: "code", Verdict: "FAIL", Detail: "expected \"14\", got \"15\""},
			},
		},
	}
	gate := []runner.GateJSONReport{
		{Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", CaseID: "chat:gate", Scenario: "gate", Tier: "lt6k", Applicable: true, Status: "FAIL", Reasons: []string{"ttft p90 exceeded"}},
		{Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", CaseID: "chat:gate", Scenario: "gate", Tier: "128-256k", Applicable: false, Status: "N/A"},
	}
	cache := []runner.CacheJSONReport{
		{Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", CaseID: "chat:cache", Design: "session", Verdict: "no cache observed"},
	}
	soak := []runner.SoakJSONReport{
		{Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", CaseID: "chat:soak", Turns: 2, Ok: 1, Failed: 1},
	}
	benchmark := []runner.BenchmarkJSONReport{
		{Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", CaseID: "chat:benchmark", Mode: "latency", Scenario: "short", TotalRequests: 10, Failed: 1,
			Assertion: &runner.AssertionJSON{Checked: 10, Passed: 9}},
	}

	inputs := []string{
		writeJSONFile(t, dir, "compat.json", compat),
		writeJSONFile(t, dir, "sanity.json", sanity),
		writeJSONFile(t, dir, "gate.json", gate),
		writeJSONFile(t, dir, "cache.json", cache),
		writeJSONFile(t, dir, "soak.json", soak),
		writeJSONFile(t, dir, "benchmark.json", benchmark),
	}
	baselinePath := writeJSONFile(t, dir, "baseline.json", baseline)
	outDir := filepath.Join(dir, "package")

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	res, err := Export(Options{
		OutDir:      outDir,
		Inputs:      inputs,
		Baselines:   []string{baselinePath},
		Supplier:    "Acme",
		Channel:     "acme-main",
		GeneratedAt: now,
	})
	if err != nil {
		t.Fatalf("Export error = %v", err)
	}
	if res.OutDir != outDir {
		t.Errorf("OutDir = %q, want %q", res.OutDir, outDir)
	}
	if res.DiffRows != 8 {
		t.Errorf("DiffRows = %d, want 8", res.DiffRows)
	}

	// Scorecard summary.
	scoreBytes, err := os.ReadFile(filepath.Join(outDir, "scorecard.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sc Scorecard
	if err := json.Unmarshal(scoreBytes, &sc); err != nil {
		t.Fatal(err)
	}
	if sc.GeneratedAt != "2026-12-21T12:00:00Z" || sc.Supplier != "Acme" || sc.Channel != "acme-main" {
		t.Errorf("scorecard metadata = %+v", sc)
	}
	if len(sc.Models) != 1 || sc.Models[0] != "m1" {
		t.Errorf("Models = %v, want [m1]", sc.Models)
	}
	if sc.Totals.CompatibilityCases != 5 || sc.Totals.CompatibilityPassed != 2 || sc.Totals.CompatibilityNotPass != 3 {
		t.Errorf("compat totals = %+v", sc.Totals)
	}
	if sc.Totals.SanityQuestions != 2 || sc.Totals.SanityPassed != 1 {
		t.Errorf("sanity totals = %+v", sc.Totals)
	}
	if sc.Totals.GateTiers != 2 || sc.Totals.GateFailed != 1 {
		t.Errorf("gate totals = %+v", sc.Totals)
	}
	if sc.Totals.CacheRuns != 1 || sc.Totals.CacheNotObserved != 1 {
		t.Errorf("cache totals = %+v", sc.Totals)
	}
	if sc.Totals.BenchmarkRequests != 10 || sc.Totals.BenchmarkFailed != 1 {
		t.Errorf("benchmark totals = %+v", sc.Totals)
	}
	if sc.Totals.SoakTurns != 2 || sc.Totals.SoakFailedTurns != 1 {
		t.Errorf("soak totals = %+v", sc.Totals)
	}
	if sc.Totals.DiffRows != 8 || sc.Totals.DiffP1 == 0 || sc.Totals.DiffP2 == 0 {
		t.Errorf("diff totals = %+v", sc.Totals)
	}

	// Diffs CSV.
	csvBytes, err := os.ReadFile(filepath.Join(outDir, "diffs.csv"))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvBytes))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 9 {
		t.Fatalf("csv rows = %d, want 9 (header + 8 diffs)", len(rows))
	}
	wantHeader := []string{"用例 ID", "协议/模态", "基线结果", "供应商结果", "差异", "优先级（P1/P2）", "业务影响", "整改建议", "验收条件", "状态", "证据路径"}
	for i, h := range wantHeader {
		if rows[0][i] != h {
			t.Errorf("header[%d] = %q, want %q", i, rows[0][i], h)
		}
	}
	byID := map[string][]string{}
	for _, row := range rows[1:] {
		byID[row[0]] = row
	}
	checkRow := func(id, baselineResult, priority, status string) []string {
		t.Helper()
		row, ok := byID[id]
		if !ok {
			t.Fatalf("diff row %s missing; rows = %v", id, byID)
		}
		if !strings.Contains(row[2], baselineResult) || row[5] != priority || row[9] != status {
			t.Errorf("%s row = %v, want baseline %q / %s / %s", id, row, baselineResult, priority, status)
		}
		if strings.Contains(strings.Join(row, "|"), "sk-test-secret123") || strings.Contains(strings.Join(row, "|"), "abcdefghij") {
			t.Errorf("%s row leaks secret: %v", id, row)
		}
		return row
	}
	row := checkRow("chat:multi-tool", "PASS", "P1", "待整改")
	if row[10] == "" {
		t.Error("chat:multi-tool row missing evidence path")
	}
	if _, err := os.Stat(filepath.Join(outDir, row[10])); err != nil {
		t.Errorf("evidence path %q missing: %v", row[10], err)
	}
	checkRow("chat:prev-fail", "FAIL", "P2", "基线共有")
	checkRow("chat:probe-one", "PASS", "P2", "待整改")
	checkRow("sanity:code-01", "NO_BASELINE", "P1", "待整改")
	checkRow("gate:chat:lt6k", "NO_BASELINE", "P1", "待整改")
	checkRow("cache:session:chat:m1", "NO_BASELINE", "P1", "待整改")
	checkRow("chat:soak", "NO_BASELINE", "P1", "待整改")
	checkRow("benchmark:latency:chat:m1:short", "NO_BASELINE", "P1", "待整改")
	if _, ok := byID["gate:chat:128-256k"]; ok {
		t.Error("N/A gate tier should not produce a diff row")
	}

	// Evidence package and manifest.
	manifestBytes, err := os.ReadFile(filepath.Join(outDir, "evidence", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != 1 || manifest.Algorithm != "sha256" || len(manifest.Files) == 0 {
		t.Fatalf("manifest = %+v", manifest)
	}
	seen := map[string]bool{}
	last := ""
	for _, f := range manifest.Files {
		if f.Path <= last {
			t.Errorf("manifest files not sorted: %q after %q", f.Path, last)
		}
		last = f.Path
		seen[f.Path] = true
		data, err := os.ReadFile(filepath.Join(outDir, "evidence", filepath.FromSlash(f.Path)))
		if err != nil {
			t.Errorf("manifest file %s missing: %v", f.Path, err)
			continue
		}
		if int64(len(data)) != f.Bytes {
			t.Errorf("%s bytes = %d, want %d", f.Path, len(data), f.Bytes)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != f.SHA256 {
			t.Errorf("%s sha256 mismatch", f.Path)
		}
	}
	for _, want := range []string{"diffs/diffs.csv", "layers/scorecard.json"} {
		if !seen[want] {
			t.Errorf("manifest missing %s: %v", want, seen)
		}
	}
	if seen["manifest.json"] {
		t.Error("manifest must not include itself")
	}
	// Markdown deliverables.
	reportMD, err := os.ReadFile(filepath.Join(outDir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"供应商准入验收报告（草稿）", "Acme", "chat", "evidence/manifest.json", "差异总数：8", "sanity-v1", "`NOT_RUN`（compatibility）：0"} {
		if !strings.Contains(string(reportMD), want) {
			t.Errorf("report.md missing %q:\n%s", want, reportMD)
		}
	}
	decisionMD, err := os.ReadFile(filepath.Join(outDir, "decision-record.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"准入判定记录（草稿）", "不通过（存在 P1 差异，需整改复测）", "计费核验结论", "最终决定与签署", "第 7 节"} {
		if !strings.Contains(string(decisionMD), want) {
			t.Errorf("decision-record.md missing %q:\n%s", want, decisionMD)
		}
	}
	// No secret anywhere in the package.
	_ = filepath.WalkDir(outDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("read %s: %v", path, err)
			return nil
		}
		text := string(data)
		for _, secret := range []string{"sk-test-secret123", "abcdefghij"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s leaks %q", path, secret)
			}
		}
		return nil
	})

	// Non-overwrite protection.
	if _, err := Export(Options{OutDir: outDir, Inputs: inputs}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("second Export error = %v, want already exists", err)
	}
}

func TestExportZipPackage(t *testing.T) {
	dir := t.TempDir()
	compat := []runner.CompatJSONReport{{
		Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", Stream: true,
		Cases: []runner.CompatJSONCase{{
			ID: "chat:basic", Name: "basic", Intent: "positive", Verdict: "PASS", Support: true,
			Evidence: []registry.Exchange{{HTTPStatus: 200, Request: json.RawMessage(`{"api_key":"sk-test-secret123"}`), Raw: `{"ok":true}`}},
		}},
	}}
	input := writeJSONFile(t, dir, "compat.json", compat)
	outDir := filepath.Join(dir, "package")
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	if _, err := Export(Options{
		OutDir: outDir, Inputs: []string{input},
		Supplier: "Acme sk-test-secret123", Channel: "main",
		GeneratedAt: now,
	}); err != nil {
		t.Fatalf("Export error = %v", err)
	}

	for _, name := range []string{"report.md", "decision-record.md"} {
		data, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "sk-test-secret123") {
			t.Errorf("%s leaks secret: %s", name, data)
		}
	}

	zipPath := filepath.Join(outDir, "evidence.zip")
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("read evidence.zip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open evidence.zip: %v", err)
	}
	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, f.Name)
		if f.Name == "evidence.zip" || f.Name == "evidence.zip.sha256" {
			t.Errorf("zip must not include itself: %s", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		disk, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(f.Name)))
		if err != nil {
			t.Errorf("zip entry %s not on disk: %v", f.Name, err)
		} else if !bytes.Equal(data, disk) {
			t.Errorf("zip entry %s differs from disk file", f.Name)
		}
		if strings.Contains(string(data), "sk-test-secret123") {
			t.Errorf("zip entry %s leaks secret", f.Name)
		}
	}
	for _, want := range []string{"report.md", "decision-record.md", "diffs.csv", "scorecard.json", "evidence/manifest.json", "evidence/layers/scorecard.json"} {
		found := false
		for _, n := range names {
			if n == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("evidence.zip missing %s; entries = %v", want, names)
		}
	}
	for i := 1; i < len(names); i++ {
		if names[i] <= names[i-1] {
			t.Errorf("zip entries not sorted: %q after %q", names[i], names[i-1])
		}
	}

	sidecar, err := os.ReadFile(filepath.Join(outDir, "evidence.zip.sha256"))
	if err != nil {
		t.Fatalf("read evidence.zip.sha256: %v", err)
	}
	sum := sha256.Sum256(raw)
	wantLine := hex.EncodeToString(sum[:]) + "  evidence.zip\n"
	if string(sidecar) != wantLine {
		t.Errorf("evidence.zip.sha256 = %q, want %q", sidecar, wantLine)
	}
}

func TestContainsSecret(t *testing.T) {
	secrets := []string{
		"Bearer abcdefghij",
		"sk-test-secret123",
		"https://user:pass@example.com/v1",
		"https://example.com/v1?api_key=topsecret",
	}
	for _, s := range secrets {
		if !ContainsSecret(s) {
			t.Errorf("ContainsSecret(%q) = false, want true", s)
		}
	}
	clean := []string{
		"https://api.example.com/v1",
		"Bearer [REDACTED]",
		"sk-[REDACTED]",
		"https://[REDACTED]@example.com/v1",
		"https://example.com/v1?api_key=[REDACTED]",
		"prompt_tokens: 12",
	}
	for _, s := range clean {
		if ContainsSecret(s) {
			t.Errorf("ContainsSecret(%q) = true, want false", s)
		}
	}
}

func TestPackageZipRefusesSecret(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "leak.txt"), []byte("token: sk-test-secret123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := packageZip(dir, time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)); err == nil || !strings.Contains(err.Error(), "credential-like") {
		t.Fatalf("packageZip error = %v, want credential-like refusal", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "evidence.zip")); !os.IsNotExist(err) {
		t.Errorf("evidence.zip exists after refused packaging (stat err %v)", err)
	}
}

func TestExportCacheTTL(t *testing.T) {
	dir := t.TempDir()
	reports := []runner.CacheTTLJSONReport{
		{Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", CaseID: "chat:cache-groups", Design: "ttl", TTLWaitMS: 300000, Verdict: "cache retained", Reasons: []string{"after-wait cached 1000"}, Failed: 0},
		{Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "responses", CaseID: "responses:cache-groups", Design: "ttl", TTLWaitMS: 300000, Verdict: "cache expired", Failed: 0},
	}
	input := writeJSONFile(t, dir, "ttl.json", reports)
	outDir := filepath.Join(dir, "pkg")
	res, err := Export(Options{OutDir: outDir, Inputs: []string{input}, GeneratedAt: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("Export error = %v", err)
	}
	if res.DiffRows != 1 {
		t.Fatalf("DiffRows = %d, want 1 (only retained TTL)", res.DiffRows)
	}
	scoreBytes, err := os.ReadFile(filepath.Join(outDir, "scorecard.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sc Scorecard
	if err := json.Unmarshal(scoreBytes, &sc); err != nil {
		t.Fatal(err)
	}
	if sc.Totals.CacheRuns != 2 || sc.Totals.CacheTTLNotExpired != 1 {
		t.Errorf("totals = %+v, want cache_runs=2 cache_ttl_not_expired=1", sc.Totals)
	}
	if len(sc.Cache) != 2 || sc.Cache[0].Design != "ttl" || sc.Cache[0].TTLWaitMS != 300000 {
		t.Errorf("cache scores = %+v", sc.Cache)
	}
	csvBytes, err := os.ReadFile(filepath.Join(outDir, "diffs.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(csvBytes), "cache:ttl:chat:m1") || !strings.Contains(string(csvBytes), "cache retained") {
		t.Errorf("diffs.csv missing ttl retained row:\n%s", csvBytes)
	}
	if strings.Contains(string(csvBytes), "responses") {
		t.Errorf("expired ttl report must not produce a diff row:\n%s", csvBytes)
	}
	reportMD, err := os.ReadFile(filepath.Join(outDir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reportMD), "ttl") || !strings.Contains(string(reportMD), "cache retained") {
		t.Errorf("report.md missing ttl row:\n%s", reportMD)
	}
}

func TestExportSemanticsObservation(t *testing.T) {
	dir := t.TempDir()
	reports := []runner.SemanticsJSONReport{{
		Model: "m1", BaseURL: "https://api.example.com/v1", APIFormat: "chat", Suite: runner.SemanticsSuite,
		Facts: map[string]string{
			"high_effort_reasoning": "more",
			"temp_high_varies":      "true",
		},
		Failed: 0,
	}}
	input := writeJSONFile(t, dir, "semantics.json", reports)
	outDir := filepath.Join(dir, "pkg")
	res, err := Export(Options{OutDir: outDir, Inputs: []string{input}, GeneratedAt: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("Export error = %v", err)
	}
	if res.DiffRows != 0 {
		t.Errorf("DiffRows = %d, want 0 (semantics is observation-only)", res.DiffRows)
	}
	scoreBytes, err := os.ReadFile(filepath.Join(outDir, "scorecard.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sc Scorecard
	if err := json.Unmarshal(scoreBytes, &sc); err != nil {
		t.Fatal(err)
	}
	if sc.Totals.SemanticsRuns != 1 || sc.Totals.SemanticsFailed != 0 {
		t.Errorf("semantics totals = %+v", sc.Totals)
	}
	if len(sc.Semantics) != 1 || sc.Semantics[0].Facts["high_effort_reasoning"] != "more" {
		t.Errorf("semantics scores = %+v", sc.Semantics)
	}
	reportMD, err := os.ReadFile(filepath.Join(outDir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reportMD), "参数语义观察") || !strings.Contains(string(reportMD), "high_effort_reasoning=more") {
		t.Errorf("report.md missing semantics section:\n%s", reportMD)
	}
}
