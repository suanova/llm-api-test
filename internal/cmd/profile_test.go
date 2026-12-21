package cmd

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llm-api-test/internal/profile"
)

func TestProfileGenerate(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	out := filepath.Join(t.TempDir(), "profiles", "m1.yaml")

	code, output := runRoot(t, "--config", cfg, "-o", out, "profile")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, output)
	}
	p, err := profile.Load(out)
	if err != nil {
		t.Fatalf("load generated profile: %v", err)
	}
	if p.Version != profile.Version || p.Model != "m1" || p.Source != "baseline-snapshot" {
		t.Errorf("profile metadata = %+v, want version 1 / m1 / baseline-snapshot", p)
	}
	if p.Reviewed != "" {
		t.Errorf("Reviewed = %q, want empty (human sets it)", p.Reviewed)
	}
	if len(p.Probes) != 208 {
		t.Errorf("Probes = %d, want 208", len(p.Probes))
	}
	checks := map[string]struct {
		outcome string
		status  int
	}{
		"chat:probe-temperature-2":                        {profile.OutcomeAccepted, 200},
		"chat:probe-temperature-above":                    {profile.OutcomeRejected, 400},
		"chat:probe-max-tokens-upper":                     {profile.OutcomeAccepted, 200},
		"chat:probe-reasoning-history-tools-missing":      {profile.OutcomeRejected, 400},
		"responses:probe-max-tokens-0":                    {profile.OutcomeRejected, 400},
		"responses:probe-stream-invalid":                  {profile.OutcomeRejected, 400},
		"responses:probe-reasoning-history-tools":         {profile.OutcomeAccepted, 200},
		"responses:probe-reasoning-history-tools-missing": {profile.OutcomeRejected, 400},
		"responses:probe-reasoning-history-no-tools":      {profile.OutcomeAccepted, 200},
		"messages:probe-temperature-2":                    {profile.OutcomeAccepted, 200},
		"messages:probe-temperature-above":                {profile.OutcomeRejected, 400},
		"messages:probe-thinking-default":                 {profile.OutcomeAccepted, 200},
		"messages:probe-tool-thinking-any":                {profile.OutcomeAccepted, 200},
		"messages:probe-temperature-1":                    {profile.OutcomeAccepted, 200},
		"messages:probe-reasoning-history-tools":          {profile.OutcomeAccepted, 200},
		"messages:probe-reasoning-history-tools-missing":  {profile.OutcomeRejected, 400},
		"messages:probe-reasoning-history-no-tools":       {profile.OutcomeAccepted, 200},
		"chat:probe-thinking-budget":                      {profile.OutcomeAccepted, 200},
		"responses:probe-thinking-budget":                 {profile.OutcomeAccepted, 200},
		"messages:probe-thinking-budget":                  {profile.OutcomeAccepted, 200},
		"chat:probe-json-escape":                          {profile.OutcomeAccepted, 200},
		"responses:probe-json-escape":                     {profile.OutcomeAccepted, 200},
		"chat:probe-logprobs-20":                          {profile.OutcomeAccepted, 200},
		"chat:probe-logprobs-21":                          {profile.OutcomeRejected, 400},
	}
	for id, want := range checks {
		obs, ok := p.Probes[id]
		if !ok {
			t.Errorf("probe %s missing from profile", id)
			continue
		}
		if obs.Outcome != want.outcome || obs.HTTPStatus != want.status {
			t.Errorf("%s = %+v, want %s/%d", id, obs, want.outcome, want.status)
		}
		if want.outcome == profile.OutcomeRejected && obs.ErrorType != "invalid_request_error" {
			t.Errorf("%s ErrorType = %q, want invalid_request_error", id, obs.ErrorType)
		}
	}
	if got := p.Probes["chat:probe-logprobs-20"].Facts["logprobs_present"]; got != "true" {
		t.Errorf("chat:probe-logprobs-20 logprobs_present = %q, want true", got)
	}
	if got := p.Probes["messages:probe-thinking-default"].Facts["reasoning_present"]; got != "true" {
		t.Errorf("messages:probe-thinking-default reasoning_present = %q, want true", got)
	}
	if got := p.Probes["messages:probe-tool-thinking-any"].Facts["tool_call_present"]; got != "true" {
		t.Errorf("messages:probe-tool-thinking-any tool_call_present = %q, want true", got)
	}
	if got := p.Probes["chat:probe-json-escape"].Facts["json_escape_ok"]; got != "true" {
		t.Errorf("chat:probe-json-escape json_escape_ok = %q, want true", got)
	}
	if got := p.Probes["responses:probe-json-escape"].Facts["json_escape_ok"]; got != "true" {
		t.Errorf("responses:probe-json-escape json_escape_ok = %q, want true", got)
	}
	if got := p.Probes["chat:probe-tool-strict"].Facts["tool_args_schema_ok"]; got != "true" {
		t.Errorf("chat:probe-tool-strict tool_args_schema_ok = %q, want true", got)
	}
	if !strings.Contains(output, "reviewed:") || !strings.Contains(output, "208 probes") {
		t.Errorf("summary output missing probe count or review hint:\n%s", output)
	}
}

func TestProfileRequiresOut(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	code, out := runRoot(t, "--config", cfg, "profile")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "-o <path> is required") {
		t.Errorf("output missing -o requirement:\n%s", out)
	}
}

func TestProfileRequiresSingleModel(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	content := fmt.Sprintf("base_url: %s\napi_key: test-key\nmodels: [m1, m2]\ncontract_reviewed: true\n", server.URL)
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "profile.yaml")
	code, output := runRoot(t, "--config", cfgPath, "-o", out, "profile")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2\noutput:\n%s", code, output)
	}
	if !strings.Contains(output, "exactly one model") {
		t.Errorf("output missing single-model requirement:\n%s", output)
	}
}

func TestProfileRefusesOverwrite(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	out := filepath.Join(t.TempDir(), "profile.yaml")

	if code, output := runRoot(t, "--config", cfg, "-o", out, "profile"); code != 0 {
		t.Fatalf("first run exit code = %d, want 0\n%s", code, output)
	}
	code, output := runRoot(t, "--config", cfg, "-o", out, "profile")
	if code != 2 {
		t.Fatalf("overwrite exit code = %d, want 2\n%s", code, output)
	}
	if !strings.Contains(output, "force") {
		t.Errorf("overwrite refusal missing --force hint:\n%s", output)
	}
	if code, output := runRoot(t, "--config", cfg, "-o", out, "profile", "--force"); code != 0 {
		t.Fatalf("--force exit code = %d, want 0\n%s", code, output)
	}
}

func TestProfilePreflightAbort(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"type":"authentication_error","message":"bad key"}}`)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	out := filepath.Join(t.TempDir(), "profile.yaml")

	code, output := runRoot(t, "--config", cfg, "-o", out, "profile")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, output)
	}
	if !strings.Contains(output, "preflight") {
		t.Errorf("output missing preflight failure:\n%s", output)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("profile file exists after failed preflight (stat err %v)", err)
	}
}

func TestProfileAbortsOnInconclusiveProbe(t *testing.T) {
	base := apiMockHandler(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte(`"temperature"`)) {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"type":"server_error","message":"boom"}}`)
			return
		}
		base(w, r)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	out := filepath.Join(t.TempDir(), "profile.yaml")

	code, output := runRoot(t, "--config", cfg, "-o", out, "profile")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, output)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("profile file exists after inconclusive probe (stat err %v)", err)
	}
}
