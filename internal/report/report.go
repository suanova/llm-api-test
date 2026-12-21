package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"llm-api-test/internal/runner"
)

// Kind identifies one machine-readable report type.
type Kind string

const (
	KindCompatibility Kind = "compatibility"
	KindSanity        Kind = "sanity"
	KindSemantics     Kind = "semantics"
	KindBenchmark     Kind = "benchmark"
	KindCacheSession  Kind = "cache-session"
	KindCacheGroups   Kind = "cache-groups"
	KindCacheTTL      Kind = "cache-ttl"
	KindGate          Kind = "gate"
	KindSoak          Kind = "soak"
)

// Options configures one deliverable export.
type Options struct {
	OutDir      string
	Inputs      []string
	Baselines   []string
	Supplier    string
	Channel     string
	GeneratedAt time.Time
}

// Result summarizes an export.
type Result struct {
	OutDir        string
	DiffRows      int
	EvidenceFiles int
	Scorecard     Scorecard
}

type reportObject struct {
	kind      Kind
	compat    *runner.CompatJSONReport
	sanity    *runner.SanityJSONReport
	semantics *runner.SemanticsJSONReport
	bench     *runner.BenchmarkJSONReport
	cache     *runner.CacheJSONReport
	groups    *runner.CacheGroupsJSONReport
	ttl       *runner.CacheTTLJSONReport
	gate      *runner.GateJSONReport
	soak      *runner.SoakJSONReport
}

type loadedInput struct {
	path    string
	name    string
	data    []byte
	objects []reportObject
}

func detectKind(raw json.RawMessage) (Kind, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", fmt.Errorf("parse report object: %w", err)
	}
	str := func(key string) string {
		var s string
		_ = json.Unmarshal(m[key], &s)
		return s
	}
	has := func(key string) bool { _, ok := m[key]; return ok }
	switch {
	case has("suite"):
		if str("suite") == runner.SemanticsSuite {
			return KindSemantics, nil
		}
		return KindSanity, nil
	case has("design"):
		switch str("design") {
		case "groups":
			return KindCacheGroups, nil
		case "session":
			return KindCacheSession, nil
		case "ttl":
			return KindCacheTTL, nil
		}
	case has("thresholds") || str("scenario") == "gate":
		return KindGate, nil
	case has("interval_ms") || has("ok_turns"):
		return KindSoak, nil
	case has("mode") && has("total_requests"):
		return KindBenchmark, nil
	case has("cases") && has("stream"):
		return KindCompatibility, nil
	}
	return "", fmt.Errorf("unrecognized report type")
}

func parseObjects(data []byte) ([]reportObject, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty JSON report")
	}
	var raws []json.RawMessage
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &raws); err != nil {
			return nil, fmt.Errorf("parse report array: %w", err)
		}
	} else {
		raws = []json.RawMessage{json.RawMessage(trimmed)}
	}
	if len(raws) == 0 {
		return nil, fmt.Errorf("report array is empty")
	}
	objects := make([]reportObject, 0, len(raws))
	for i, raw := range raws {
		kind, err := detectKind(raw)
		if err != nil {
			return nil, fmt.Errorf("report[%d]: %w", i, err)
		}
		obj := reportObject{kind: kind}
		if err := json.Unmarshal(raw, typedTarget(kind, &obj)); err != nil {
			return nil, fmt.Errorf("report[%d] %s: %w", i, kind, err)
		}
		objects = append(objects, obj)
	}
	return objects, nil
}

func typedTarget(kind Kind, obj *reportObject) any {
	switch kind {
	case KindCompatibility:
		obj.compat = &runner.CompatJSONReport{}
		return obj.compat
	case KindSanity:
		obj.sanity = &runner.SanityJSONReport{}
		return obj.sanity
	case KindSemantics:
		obj.semantics = &runner.SemanticsJSONReport{}
		return obj.semantics
	case KindBenchmark:
		obj.bench = &runner.BenchmarkJSONReport{}
		return obj.bench
	case KindCacheSession:
		obj.cache = &runner.CacheJSONReport{}
		return obj.cache
	case KindCacheGroups:
		obj.groups = &runner.CacheGroupsJSONReport{}
		return obj.groups
	case KindCacheTTL:
		obj.ttl = &runner.CacheTTLJSONReport{}
		return obj.ttl
	case KindGate:
		obj.gate = &runner.GateJSONReport{}
		return obj.gate
	case KindSoak:
		obj.soak = &runner.SoakJSONReport{}
		return obj.soak
	}
	return nil
}

func loadInput(path string) (*loadedInput, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	objects, err := parseObjects(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &loadedInput{path: path, name: filepath.Base(path), data: data, objects: objects}, nil
}

type baselineCase struct {
	Verdict string
	Detail  string
}

type baselineIndex struct {
	compat map[string]baselineCase
	sanity map[string]baselineCase
}

func loadBaselines(paths []string) (*baselineIndex, []loadedInput, error) {
	idx := &baselineIndex{compat: map[string]baselineCase{}, sanity: map[string]baselineCase{}}
	var loaded []loadedInput
	for _, path := range paths {
		in, err := loadInput(path)
		if err != nil {
			return nil, nil, err
		}
		for _, obj := range in.objects {
			switch obj.kind {
			case KindCompatibility:
				for _, c := range obj.compat.Cases {
					idx.compat[baselineKey(obj.compat.APIFormat, c.ID)] = baselineCase{Verdict: c.Verdict, Detail: c.Detail}
				}
			case KindSanity:
				for _, c := range obj.sanity.Cases {
					idx.sanity[baselineKey(obj.sanity.APIFormat, c.ID)] = baselineCase{Verdict: c.Verdict, Detail: c.Detail}
				}
			}
		}
		loaded = append(loaded, *in)
	}
	return idx, loaded, nil
}

func baselineKey(format, id string) string { return format + "|" + id }

// CaseFinding is one non-passing compatibility or sanity case.
type CaseFinding struct {
	ID           string `json:"id"`
	Intent       string `json:"intent,omitempty"`
	Verdict      string `json:"verdict"`
	Detail       string `json:"detail,omitempty"`
	EvidencePath string `json:"evidence_path,omitempty"`
}

// CompatScore is the normalized scorecard section for one compatibility run.
type CompatScore struct {
	Model         string                    `json:"model"`
	BaseURL       string                    `json:"base_url"`
	APIFormat     string                    `json:"api_format"`
	Stream        bool                      `json:"stream"`
	Support       bool                      `json:"support"`
	Profile       *runner.CompatJSONProfile `json:"profile,omitempty"`
	Total         int                       `json:"total"`
	Passed        int                       `json:"passed"`
	Failed        int                       `json:"failed"`
	Inconclusive  int                       `json:"inconclusive"`
	NotRun        int                       `json:"not_run"`
	DefaultTotal  int                       `json:"default_total"`
	DefaultPassed int                       `json:"default_passed"`
	ProbeTotal    int                       `json:"probe_total"`
	ProbePassed   int                       `json:"probe_passed"`
	NonPass       []CaseFinding             `json:"non_pass,omitempty"`
}

// SanityScore is the normalized scorecard section for one sanity run.
type SanityScore struct {
	Model     string                    `json:"model"`
	BaseURL   string                    `json:"base_url"`
	APIFormat string                    `json:"api_format"`
	Suite     string                    `json:"suite"`
	Support   bool                      `json:"support"`
	Passed    int                       `json:"passed"`
	Total     int                       `json:"total"`
	Domains   []runner.SanityDomainJSON `json:"domains,omitempty"`
	NonPass   []CaseFinding             `json:"non_pass,omitempty"`
}

// SemanticsScore is the normalized scorecard section for one semantics run
// (observation-only facts, no pass/fail gate).
type SemanticsScore struct {
	Model     string            `json:"model"`
	BaseURL   string            `json:"base_url"`
	APIFormat string            `json:"api_format"`
	Suite     string            `json:"suite"`
	Facts     map[string]string `json:"facts,omitempty"`
	Failed    int               `json:"failed"`
}

// BenchmarkScore is the normalized scorecard section for one benchmark run.
type BenchmarkScore struct {
	Model         string                `json:"model"`
	BaseURL       string                `json:"base_url"`
	APIFormat     string                `json:"api_format"`
	CaseID        string                `json:"case_id"`
	Mode          string                `json:"mode"`
	Scenario      string                `json:"scenario,omitempty"`
	Prompt        string                `json:"prompt,omitempty"`
	TotalRequests int                   `json:"total_requests"`
	Failed        int                   `json:"failed"`
	Assertion     *runner.AssertionJSON `json:"assertion,omitempty"`
	Valid         *runner.ValidJSON     `json:"valid,omitempty"`
	TTFT          *runner.StatsJSON     `json:"ttft,omitempty"`
	Total         runner.StatsJSON      `json:"total"`
	ElapsedMS     int64                 `json:"elapsed_ms"`
	StartedAt     string                `json:"started_at,omitempty"`
	FinishedAt    string                `json:"finished_at,omitempty"`
}

// CacheScore is the normalized scorecard section for one cache run.
type CacheScore struct {
	Model               string   `json:"model"`
	BaseURL             string   `json:"base_url"`
	APIFormat           string   `json:"api_format"`
	CaseID              string   `json:"case_id"`
	Design              string   `json:"design"`
	TotalInputContract  string   `json:"total_input_contract"`
	Verdict             string   `json:"verdict"`
	Failed              int      `json:"failed"`
	SessionTokenHitRate *float64 `json:"session_token_hit_rate,omitempty"`
	WarmTokenHitRate    *float64 `json:"warm_token_hit_rate,omitempty"`
	WarmMinusColdTTFTMS *int64   `json:"warm_minus_cold_ttft_ms,omitempty"`
	ColdPollution       int      `json:"cold_pollution,omitempty"`
	TTLWaitMS           int64    `json:"ttl_wait_ms,omitempty"`
	Reasons             []string `json:"reasons,omitempty"`
}

// GateScore is the normalized scorecard section for one TTFT gate tier.
type GateScore struct {
	Model            string            `json:"model"`
	BaseURL          string            `json:"base_url"`
	APIFormat        string            `json:"api_format"`
	CaseID           string            `json:"case_id"`
	Tier             string            `json:"tier"`
	Applicable       bool              `json:"applicable"`
	Status           string            `json:"status"`
	Reasons          []string          `json:"reasons,omitempty"`
	Valid            int               `json:"valid"`
	OutOfTier        int               `json:"out_of_tier"`
	TTFT             *runner.StatsJSON `json:"ttft,omitempty"`
	CompletionTokens *runner.StatsJSON `json:"completion_tokens,omitempty"`
	CacheStatus      string            `json:"cache_status,omitempty"`
}

// SoakScore is the normalized scorecard section for one soak session.
type SoakScore struct {
	Model     string                      `json:"model"`
	BaseURL   string                      `json:"base_url"`
	APIFormat string                      `json:"api_format"`
	CaseID    string                      `json:"case_id"`
	Turns     int                         `json:"turns"`
	Ok        int                         `json:"ok_turns"`
	Failed    int                         `json:"failed_turns"`
	Aborted   bool                        `json:"aborted"`
	OKRate    float64                     `json:"ok_rate"`
	Classes   []runner.SoakJSONClassCount `json:"classes,omitempty"`
	ElapsedMS int64                       `json:"elapsed_ms"`
}

// InputSummary records one input file and its sanitized layer file.
type InputSummary struct {
	Name    string   `json:"name"`
	Layer   string   `json:"layer"`
	Reports int      `json:"reports"`
	Kinds   []string `json:"kinds"`
}

// BaselineSummary records one baseline input file.
type BaselineSummary struct {
	Name  string `json:"name"`
	Layer string `json:"layer"`
}

// Totals summarizes the package.
type Totals struct {
	CompatibilityCases   int `json:"compatibility_cases"`
	CompatibilityPassed  int `json:"compatibility_passed"`
	CompatibilityNotPass int `json:"compatibility_not_pass"`
	SanityQuestions      int `json:"sanity_questions"`
	SanityPassed         int `json:"sanity_passed"`
	SemanticsRuns        int `json:"semantics_runs"`
	SemanticsFailed      int `json:"semantics_failed"`
	GateTiers            int `json:"gate_tiers"`
	GateFailed           int `json:"gate_failed"`
	GateInconclusive     int `json:"gate_inconclusive"`
	CacheRuns            int `json:"cache_runs"`
	CacheNotObserved     int `json:"cache_not_observed"`
	CacheTTLNotExpired   int `json:"cache_ttl_not_expired"`
	BenchmarkRequests    int `json:"benchmark_requests"`
	BenchmarkFailed      int `json:"benchmark_failed_requests"`
	SoakTurns            int `json:"soak_turns"`
	SoakFailedTurns      int `json:"soak_failed_turns"`
	DiffRows             int `json:"diff_rows"`
	DiffP1               int `json:"diff_p1"`
	DiffP2               int `json:"diff_p2"`
}

// Scorecard is the deterministic summary written to scorecard.json.
type Scorecard struct {
	Version       int               `json:"version"`
	GeneratedAt   string            `json:"generated_at"`
	Supplier      string            `json:"supplier,omitempty"`
	Channel       string            `json:"channel,omitempty"`
	Inputs        []InputSummary    `json:"inputs"`
	Baselines     []BaselineSummary `json:"baselines,omitempty"`
	Models        []string          `json:"models"`
	APIFormats    []string          `json:"api_formats"`
	Totals        Totals            `json:"totals"`
	Compatibility []CompatScore     `json:"compatibility,omitempty"`
	Sanity        []SanityScore     `json:"sanity,omitempty"`
	Semantics     []SemanticsScore  `json:"semantics,omitempty"`
	Benchmarks    []BenchmarkScore  `json:"benchmarks,omitempty"`
	Cache         []CacheScore      `json:"cache,omitempty"`
	Gate          []GateScore       `json:"gate,omitempty"`
	Soak          []SoakScore       `json:"soak,omitempty"`
}

// DiffRow is one row of the E-4 remediation table.
type DiffRow struct {
	Model          string
	CaseID         string
	Protocol       string
	BaselineResult string
	SupplierResult string
	Difference     string
	Priority       string
	BusinessImpact string
	Remediation    string
	Acceptance     string
	Status         string
	EvidencePath   string
}

// Manifest lists every file in the evidence directory with its SHA256.
type Manifest struct {
	Version     int            `json:"version"`
	Algorithm   string         `json:"algorithm"`
	GeneratedAt string         `json:"generated_at"`
	Files       []ManifestFile `json:"files"`
}

// ManifestFile is one evidence file entry.
type ManifestFile struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

var safePart = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func safeComponent(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "unknown"
	}
	return safePart.ReplaceAllString(s, "_")
}

func uniqueName(used map[string]bool, name string) string {
	if !used[name] {
		used[name] = true
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if !used[cand] {
			used[cand] = true
			return cand
		}
	}
}

func writeSanitizedJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	sanitized, err := SanitizeJSONBytes(b)
	if err != nil {
		return err
	}
	return os.WriteFile(path, sanitized, 0o644)
}

func writePlainJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// Export builds the standard deliverable package (scorecard, E-4 diff CSV,
// sanitized evidence directory and SHA256 manifest).
func Export(opts Options) (*Result, error) {
	if strings.TrimSpace(opts.OutDir) == "" {
		return nil, fmt.Errorf("out dir is required")
	}
	if len(opts.Inputs) == 0 {
		return nil, fmt.Errorf("at least one report input is required")
	}
	if _, err := os.Stat(opts.OutDir); err == nil {
		return nil, fmt.Errorf("output directory %q already exists; choose a new work directory", opts.OutDir)
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("stat out dir %q: %w", opts.OutDir, err)
	}
	now := opts.GeneratedAt
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	generatedAt := now.Format(time.RFC3339)

	inputs := make([]*loadedInput, 0, len(opts.Inputs))
	for _, path := range opts.Inputs {
		in, err := loadInput(path)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, in)
	}
	base, baseInputs, err := loadBaselines(opts.Baselines)
	if err != nil {
		return nil, err
	}

	evidenceDir := filepath.Join(opts.OutDir, "evidence")
	for _, sub := range []string{"layers", "requests", "diffs"} {
		if err := os.MkdirAll(filepath.Join(evidenceDir, sub), 0o755); err != nil {
			return nil, err
		}
	}

	sc := Scorecard{
		Version:     1,
		GeneratedAt: generatedAt,
		Supplier:    sanitizeString(opts.Supplier),
		Channel:     sanitizeString(opts.Channel),
	}
	usedLayers := map[string]bool{}
	usedRequests := map[string]bool{}
	modelSet := map[string]bool{}
	formatSet := map[string]bool{}
	var diffs []DiffRow

	// Baseline layers are copied for traceability but not scored.
	for _, b := range baseInputs {
		layerName := uniqueName(usedLayers, "baseline-"+safeComponent(b.name))
		layerRel := "layers/" + layerName
		sanitized, err := SanitizeJSONBytes(b.data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", b.path, err)
		}
		if err := os.WriteFile(filepath.Join(evidenceDir, filepath.FromSlash(layerRel)), sanitized, 0o644); err != nil {
			return nil, err
		}
		sc.Baselines = append(sc.Baselines, BaselineSummary{Name: b.name, Layer: layerRel})
	}

	for _, in := range inputs {
		layerName := uniqueName(usedLayers, safeComponent(in.name))
		layerRel := "layers/" + layerName
		sanitized, err := SanitizeJSONBytes(in.data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", in.path, err)
		}
		if err := os.WriteFile(filepath.Join(evidenceDir, filepath.FromSlash(layerRel)), sanitized, 0o644); err != nil {
			return nil, err
		}
		summary := InputSummary{Name: in.name, Layer: layerRel, Reports: len(in.objects)}
		kindSet := map[string]bool{}
		for _, obj := range in.objects {
			kindSet[string(obj.kind)] = true
			switch obj.kind {
			case KindCompatibility:
				r := obj.compat
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				cs := CompatScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat,
					Stream: r.Stream, Support: r.Support, Profile: r.Profile,
				}
				for _, c := range r.Cases {
					cs.Total++
					sc.Totals.CompatibilityCases++
					if c.Intent == "probe" {
						cs.ProbeTotal++
					} else {
						cs.DefaultTotal++
					}
					var evPath string
					if len(c.Evidence) > 0 || c.Verdict != "PASS" {
						evPath, err = writeCaseEvidence(evidenceDir, usedRequests, "compat", r.Model, r.APIFormat, c.ID, map[string]any{
							"kind": "compatibility", "model": r.Model, "base_url": r.BaseURL, "api_format": r.APIFormat,
							"case_id": c.ID, "name": c.Name, "intent": c.Intent, "verdict": c.Verdict,
							"detail": c.Detail, "profile": r.Profile, "evidence": c.Evidence,
						})
						if err != nil {
							return nil, err
						}
					}
					switch c.Verdict {
					case "PASS":
						cs.Passed++
						sc.Totals.CompatibilityPassed++
						if c.Intent == "probe" {
							cs.ProbePassed++
						} else {
							cs.DefaultPassed++
						}
					default:
						sc.Totals.CompatibilityNotPass++
						switch c.Verdict {
						case "FAIL":
							cs.Failed++
						case "INCONCLUSIVE":
							cs.Inconclusive++
						case "NOT_RUN":
							cs.NotRun++
						}
						cs.NonPass = append(cs.NonPass, CaseFinding{
							ID: c.ID, Intent: c.Intent, Verdict: c.Verdict, Detail: c.Detail, EvidencePath: evPath,
						})
						diffs = append(diffs, compatDiff(r.APIFormat, r.Model, c, base, evPath))
					}
				}
				sc.Compatibility = append(sc.Compatibility, cs)

			case KindSanity:
				r := obj.sanity
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				ss := SanityScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat,
					Suite: r.Suite, Support: r.Support, Passed: r.Passed, Total: r.Total, Domains: r.Domains,
				}
				sc.Totals.SanityQuestions += r.Total
				sc.Totals.SanityPassed += r.Passed
				for _, c := range r.Cases {
					if c.Verdict == "PASS" {
						continue
					}
					evPath, err := writeCaseEvidence(evidenceDir, usedRequests, "sanity", r.Model, r.APIFormat, c.ID, map[string]any{
						"kind": "sanity", "model": r.Model, "base_url": r.BaseURL, "api_format": r.APIFormat,
						"suite": r.Suite, "case_id": c.ID, "domain": c.Domain, "prompt": c.Prompt,
						"expected": c.Expected, "grade": c.Grade, "verdict": c.Verdict, "actual": c.Actual,
						"detail": c.Detail, "evidence": c.Evidence,
					})
					if err != nil {
						return nil, err
					}
					ss.NonPass = append(ss.NonPass, CaseFinding{ID: c.ID, Verdict: c.Verdict, Detail: c.Detail, EvidencePath: evPath})
					diffs = append(diffs, sanityDiff(r.APIFormat, r.Model, c, base, evPath))
				}
				sc.Sanity = append(sc.Sanity, ss)

			case KindSemantics:
				r := obj.semantics
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				facts := make(map[string]string, len(r.Facts))
				for k, v := range r.Facts {
					facts[k] = sanitizeString(v)
				}
				sc.Semantics = append(sc.Semantics, SemanticsScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat,
					Suite: r.Suite, Facts: facts, Failed: r.Failed,
				})
				sc.Totals.SemanticsRuns++
				sc.Totals.SemanticsFailed += r.Failed

			case KindBenchmark:
				r := obj.bench
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				bs := BenchmarkScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat,
					CaseID: r.CaseID, Mode: r.Mode, Scenario: r.Scenario, Prompt: r.Prompt,
					TotalRequests: r.TotalRequests, Failed: r.Failed, Assertion: r.Assertion,
					Valid: r.Valid, TTFT: r.TTFT, Total: r.Total, ElapsedMS: r.ElapsedMS,
					StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
				}
				sc.Benchmarks = append(sc.Benchmarks, bs)
				sc.Totals.BenchmarkRequests += r.TotalRequests
				sc.Totals.BenchmarkFailed += r.Failed
				assertFail := r.Assertion != nil && r.Assertion.Checked != r.Assertion.Passed
				if r.Failed > 0 || assertFail {
					id := fmt.Sprintf("benchmark:%s:%s:%s:%s", r.Mode, r.APIFormat, r.Model, r.Scenario)
					if r.Scenario == "" {
						id = fmt.Sprintf("benchmark:%s:%s:%s:%s", r.Mode, r.APIFormat, r.Model, r.Prompt)
					}
					detail := fmt.Sprintf("failed %d/%d", r.Failed, r.TotalRequests)
					if r.Assertion != nil {
						detail += fmt.Sprintf("; assertion %d/%d", r.Assertion.Passed, r.Assertion.Checked)
					}
					diffs = append(diffs, DiffRow{
						Model: r.Model, CaseID: id, Protocol: r.APIFormat, BaselineResult: "NO_BASELINE",
						SupplierResult: detail, Difference: detail, Priority: "P1",
						BusinessImpact: "基准场景出现失败请求或答案断言不通过，影响性能/功能结论",
						Remediation:    "排查失败请求与断言差异后按相同参数复测",
						Acceptance:     "相同 benchmark 配置复测 0 失败且断言全部通过",
						Status:         "待整改", EvidencePath: layerRel,
					})
				}

			case KindCacheSession:
				r := obj.cache
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				cs := CacheScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat, CaseID: r.CaseID,
					Design: r.Design, TotalInputContract: r.TotalInputContract, Verdict: r.Verdict, Failed: r.FailedTurns,
					SessionTokenHitRate: r.SessionHitRate, WarmTokenHitRate: r.WarmHitRate,
				}
				sc.Cache = append(sc.Cache, cs)
				sc.Totals.CacheRuns++
				if r.Verdict != "cache observed" {
					sc.Totals.CacheNotObserved++
					diffs = append(diffs, cacheDiff(r.APIFormat, r.Model, r.Design, r.Verdict, r.FailedTurns, layerRel))
				}

			case KindCacheGroups:
				r := obj.groups
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				cs := CacheScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat, CaseID: r.CaseID,
					Design: r.Design, TotalInputContract: r.TotalInputContract, Verdict: r.Verdict, Failed: r.Failed,
					WarmMinusColdTTFTMS: r.WarmMinusColdTTFTMS, ColdPollution: r.ColdPollution,
				}
				sc.Cache = append(sc.Cache, cs)
				sc.Totals.CacheRuns++
				if r.Verdict != "cache observed" {
					sc.Totals.CacheNotObserved++
					diffs = append(diffs, cacheDiff(r.APIFormat, r.Model, r.Design, r.Verdict, r.Failed, layerRel))
				}

			case KindCacheTTL:
				r := obj.ttl
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				cs := CacheScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat, CaseID: r.CaseID,
					Design: r.Design, Verdict: r.Verdict, Failed: r.Failed, TTLWaitMS: r.TTLWaitMS, Reasons: r.Reasons,
				}
				sc.Cache = append(sc.Cache, cs)
				sc.Totals.CacheRuns++
				if r.Verdict != "cache expired" {
					sc.Totals.CacheTTLNotExpired++
					diffs = append(diffs, cacheTTLDiff(r.APIFormat, r.Model, r.Verdict, r.Reasons, r.Failed, layerRel))
				}

			case KindGate:
				r := obj.gate
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				gs := GateScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat, CaseID: r.CaseID,
					Tier: r.Tier, Applicable: r.Applicable, Status: r.Status, Reasons: r.Reasons,
					Valid: r.Valid, OutOfTier: r.OutOfTier, TTFT: r.TTFT,
					CompletionTokens: r.CompletionTokens, CacheStatus: r.Cache.Status,
				}
				sc.Gate = append(sc.Gate, gs)
				sc.Totals.GateTiers++
				switch r.Status {
				case "FAIL":
					sc.Totals.GateFailed++
				case "INCONCLUSIVE":
					sc.Totals.GateInconclusive++
				}
				if r.Status == "FAIL" || r.Status == "INCONCLUSIVE" {
					detail := r.Status
					if len(r.Reasons) > 0 {
						detail += ": " + strings.Join(r.Reasons, "; ")
					}
					status := "待整改"
					if r.Status == "INCONCLUSIVE" {
						status = "待复测"
					}
					diffs = append(diffs, DiffRow{
						Model: r.Model, CaseID: fmt.Sprintf("gate:%s:%s", r.APIFormat, r.Tier), Protocol: r.APIFormat,
						BaselineResult: "NO_BASELINE", SupplierResult: detail, Difference: detail, Priority: "P1",
						BusinessImpact: "TTFT 门槛或前缀缓存承诺未满足/未确认，影响该入口准入",
						Remediation:    "按 A.5.1/A.5.2 门槛排查延迟或缓存命中后在该档位复测",
						Acceptance:     "同档位 TTFT gate 复测 PASS 并附证据",
						Status:         status, EvidencePath: layerRel,
					})
				}

			case KindSoak:
				r := obj.soak
				modelSet[r.Model] = true
				formatSet[r.APIFormat] = true
				okRate := 0.0
				if r.Turns > 0 {
					okRate = float64(r.Ok) / float64(r.Turns)
				}
				ss := SoakScore{
					Model: r.Model, BaseURL: sanitizeString(r.BaseURL), APIFormat: r.APIFormat, CaseID: r.CaseID,
					Turns: r.Turns, Ok: r.Ok, Failed: r.Failed, Aborted: r.Aborted, OKRate: okRate,
					Classes: r.Classes, ElapsedMS: r.ElapsedMS,
				}
				sc.Soak = append(sc.Soak, ss)
				sc.Totals.SoakTurns += r.Turns
				sc.Totals.SoakFailedTurns += r.Failed
				if r.Failed > 0 || r.Aborted {
					detail := fmt.Sprintf("ok %d/%d, failed %d, aborted %v", r.Ok, r.Turns, r.Failed, r.Aborted)
					id := r.CaseID
					if id == "" {
						id = fmt.Sprintf("soak:%s:%s", r.APIFormat, r.Model)
					}
					diffs = append(diffs, DiffRow{
						Model: r.Model, CaseID: id, Protocol: r.APIFormat, BaselineResult: "NO_BASELINE",
						SupplierResult: detail, Difference: detail, Priority: "P1",
						BusinessImpact: "长稳运行出现失败轮次或提前中止，影响可用性准入",
						Remediation:    "按失败分类排查断流/超时/连接问题后重新执行 soak",
						Acceptance:     "复测 soak 满足可用率门槛且无系统性断流/丢流",
						Status:         "待整改", EvidencePath: layerRel,
					})
				}
			}
		}
		for k := range kindSet {
			summary.Kinds = append(summary.Kinds, k)
		}
		sort.Strings(summary.Kinds)
		sc.Inputs = append(sc.Inputs, summary)
	}
	for m := range modelSet {
		sc.Models = append(sc.Models, m)
	}
	for f := range formatSet {
		sc.APIFormats = append(sc.APIFormats, f)
	}
	sort.Strings(sc.Models)
	sort.Strings(sc.APIFormats)

	sort.Slice(diffs, func(i, j int) bool {
		if diffs[i].Protocol != diffs[j].Protocol {
			return diffs[i].Protocol < diffs[j].Protocol
		}
		if diffs[i].CaseID != diffs[j].CaseID {
			return diffs[i].CaseID < diffs[j].CaseID
		}
		return diffs[i].EvidencePath < diffs[j].EvidencePath
	})
	sc.Totals.DiffRows = len(diffs)
	for _, d := range diffs {
		if d.Priority == "P1" {
			sc.Totals.DiffP1++
		} else {
			sc.Totals.DiffP2++
		}
	}

	csvBytes, err := diffCSV(diffs)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opts.OutDir, "diffs.csv"), csvBytes, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(evidenceDir, "diffs", "diffs.csv"), csvBytes, 0o644); err != nil {
		return nil, err
	}

	scoreBytes, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return nil, err
	}
	sanitizedScore, err := SanitizeJSONBytes(scoreBytes)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opts.OutDir, "scorecard.json"), sanitizedScore, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(evidenceDir, "layers", "scorecard.json"), sanitizedScore, 0o644); err != nil {
		return nil, err
	}

	files, err := manifestFiles(evidenceDir)
	if err != nil {
		return nil, err
	}
	manifest := Manifest{Version: 1, Algorithm: "sha256", GeneratedAt: generatedAt, Files: files}
	if err := writePlainJSON(filepath.Join(evidenceDir, "manifest.json"), manifest); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opts.OutDir, "report.md"), []byte(sanitizeString(renderReport(sc, diffs, len(files)))), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opts.OutDir, "decision-record.md"), []byte(sanitizeString(renderDecisionRecord(sc, diffs))), 0o644); err != nil {
		return nil, err
	}
	if _, err := packageZip(opts.OutDir, now); err != nil {
		return nil, err
	}
	return &Result{OutDir: opts.OutDir, DiffRows: len(diffs), EvidenceFiles: len(files), Scorecard: sc}, nil
}

func writeCaseEvidence(evidenceDir string, used map[string]bool, kind, model, format, caseID string, payload any) (string, error) {
	name := safeComponent(caseID) + ".json"
	rel := filepath.ToSlash(filepath.Join("requests", kind, safeComponent(model), safeComponent(format), name))
	rel = uniqueName(used, rel)
	path := filepath.Join(evidenceDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := writeSanitizedJSON(path, payload); err != nil {
		return "", err
	}
	return "evidence/" + rel, nil
}

func compatDiff(format, model string, c runner.CompatJSONCase, base *baselineIndex, evidencePath string) DiffRow {
	bc, hasBase := base.compat[baselineKey(format, c.ID)]
	supplier := resultText(c.Verdict, c.Detail)
	baselineResult := "NO_BASELINE"
	if hasBase {
		baselineResult = resultText(bc.Verdict, bc.Detail)
	}
	baselineSame := hasBase && bc.Verdict == c.Verdict
	priority := "P1"
	switch {
	case baselineSame:
		priority = "P2"
	case c.Intent == "probe":
		priority = "P2"
	case c.Intent == "negative" && c.Verdict == "FAIL":
		priority = "P2"
	}
	difference := c.Detail
	if difference == "" {
		difference = c.Verdict
	}
	if hasBase {
		if baselineSame {
			difference = "基线共有：" + difference
		} else {
			difference = fmt.Sprintf("基线 %s，供应商 %s：%s", bc.Verdict, c.Verdict, difference)
		}
	}
	impact := "协议核心断言未通过或未执行，可能阻断该入口准入"
	switch c.Intent {
	case "probe":
		impact = "基线能力/参数差异，影响兼容性或能力声明"
	case "negative":
		impact = "错误校验或兼容字段行为差异"
	}
	if baselineSame {
		impact = "官方基线共有异常，不归责供应商"
	}
	status, remediation, acceptance := remediationFor(c.Verdict, baselineSame, "同用例 ID")
	return DiffRow{
		Model: model, CaseID: c.ID, Protocol: format, BaselineResult: baselineResult, SupplierResult: supplier,
		Difference: difference, Priority: priority, BusinessImpact: impact,
		Remediation: remediation, Acceptance: acceptance, Status: status, EvidencePath: evidencePath,
	}
}

func sanityDiff(format, model string, c runner.SanityJSONCase, base *baselineIndex, evidencePath string) DiffRow {
	bc, hasBase := base.sanity[baselineKey(format, c.ID)]
	supplier := resultText(c.Verdict, c.Detail)
	baselineResult := "NO_BASELINE"
	if hasBase {
		baselineResult = resultText(bc.Verdict, bc.Detail)
	}
	baselineSame := hasBase && bc.Verdict == c.Verdict
	priority := "P1"
	if baselineSame {
		priority = "P2"
	}
	difference := c.Detail
	if difference == "" {
		difference = c.Verdict
	}
	if hasBase {
		if baselineSame {
			difference = "基线共有：" + difference
		} else {
			difference = fmt.Sprintf("基线 %s，供应商 %s：%s", bc.Verdict, c.Verdict, difference)
		}
	}
	impact := "基础质量 sanity 未通过，可能出现明显输出质量问题"
	if baselineSame {
		impact = "官方基线共有异常，不归责供应商"
	}
	status, remediation, acceptance := remediationFor(c.Verdict, baselineSame, "同题目 ID")
	return DiffRow{
		Model: model, CaseID: c.ID, Protocol: format, BaselineResult: baselineResult, SupplierResult: supplier,
		Difference: difference, Priority: priority, BusinessImpact: impact,
		Remediation: remediation, Acceptance: acceptance, Status: status, EvidencePath: evidencePath,
	}
}

func cacheTTLDiff(format, model, verdict string, reasons []string, failed int, layer string) DiffRow {
	detail := verdict
	if len(reasons) > 0 {
		detail += ": " + strings.Join(reasons, "; ")
	}
	if failed > 0 {
		detail += fmt.Sprintf(" (failed %d)", failed)
	}
	status := "待整改"
	if verdict == "inconclusive" {
		status = "待复测"
	}
	return DiffRow{
		Model: model, CaseID: fmt.Sprintf("cache:ttl:%s:%s", format, model), Protocol: format,
		BaselineResult: "NO_BASELINE", SupplierResult: detail, Difference: detail, Priority: "P1",
		BusinessImpact: "前缀缓存超过声明 TTL 后仍未失效（或无法确认），影响缓存契约与计费/命中判定",
		Remediation:    "核对供应商缓存 TTL 声明与闲置回收行为后按相同等待窗口复测",
		Acceptance:     "闲置超过声明 TTL 后缓存失效（cached=0），或修正声明后复测一致",
		Status:         status, EvidencePath: layer,
	}
}

func cacheDiff(format, model, design, verdict string, failed int, layer string) DiffRow {
	detail := verdict
	if failed > 0 {
		detail += fmt.Sprintf(" (failed %d)", failed)
	}
	status := "待整改"
	if verdict == "inconclusive" {
		status = "待复测"
	}
	return DiffRow{
		Model: model, CaseID: fmt.Sprintf("cache:%s:%s:%s", design, format, model), Protocol: format,
		BaselineResult: "NO_BASELINE", SupplierResult: detail, Difference: detail, Priority: "P1",
		BusinessImpact: "前缀缓存未观测到命中或无法确认，影响缓存准入判定",
		Remediation:    "检查缓存字段与 prefix 稳定性后重新执行 cache 测试",
		Acceptance:     "复测 cache verdict 为 cache observed 并附证据",
		Status:         status, EvidencePath: layer,
	}
}

func resultText(verdict, detail string) string {
	if detail == "" {
		return verdict
	}
	return verdict + ": " + detail
}

func remediationFor(verdict string, baselineSame bool, idLabel string) (status, remediation, acceptance string) {
	if baselineSame {
		return "基线共有", "记录为基线共有异常，无需供应商整改", "接受基线共有记录"
	}
	switch verdict {
	case "FAIL":
		return "待整改", "按差异修复接口行为，或提供限制说明并复评", idLabel + " 复测 PASS 并附证据"
	case "INCONCLUSIVE":
		return "待复测", "检查网络/超时/限流后定向复测", idLabel + " 复测得到 PASS/FAIL 结论并附证据"
	case "NOT_RUN":
		return "待补测", "修复 basic 门禁或更新 reviewed profile 后补测", idLabel + " 补测并输出 PASS/FAIL 证据"
	default:
		return "待整改", "按差异修复后复测", idLabel + " 复测 PASS 并附证据"
	}
}

func diffCSV(rows []DiffRow) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{"用例 ID", "协议/模态", "基线结果", "供应商结果", "差异", "优先级（P1/P2）", "业务影响", "整改建议", "验收条件", "状态", "证据路径"}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, r := range rows {
		cells := []string{r.CaseID, r.Protocol, r.BaselineResult, r.SupplierResult, r.Difference, r.Priority, r.BusinessImpact, r.Remediation, r.Acceptance, r.Status, r.EvidencePath}
		for i := range cells {
			cells[i] = sanitizeString(cells[i])
		}
		if err := w.Write(cells); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func manifestFiles(evidenceDir string) ([]ManifestFile, error) {
	var files []ManifestFile
	err := filepath.WalkDir(evidenceDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(evidenceDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "manifest.json" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		files = append(files, ManifestFile{Path: rel, Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}
