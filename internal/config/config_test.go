package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func clearEnv(t *testing.T) {
	t.Helper()
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("OPENAI_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
}

func TestLoadRequiresContractReview(t *testing.T) {
	clearEnv(t)
	path := writeConfigFile(t, "base_url: https://api.example.com\nmodels: [m1]\napi_key: k\n")
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "contract_reviewed") {
		t.Fatalf("Load error = %v, want contract_reviewed gate", err)
	}
}

func TestLoadContractReviewedAndLimits(t *testing.T) {
	clearEnv(t)
	path := writeConfigFile(t, `base_url: https://api.example.com
models: [m1]
api_key: k
contract_reviewed: true
contract_review_note: "checked 2026-12-21"
limits:
  max_requests: 950
  timeout_seconds: 90
  max_output_tokens: 4096
  max_input_bytes: 100000
  max_estimated_cost: 60
  input_cost_per_million: 8
  output_cost_per_million: 28
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load error = %v", err)
	}
	if !cfg.ContractReviewed || cfg.ContractReviewNote != "checked 2026-12-21" {
		t.Errorf("contract fields = %v / %q", cfg.ContractReviewed, cfg.ContractReviewNote)
	}
	if cfg.BaseURL != "https://api.example.com/v1" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.Limits.MaxRequests != 950 || cfg.Limits.TimeoutSeconds != 90 || cfg.Limits.MaxOutputTokens != 4096 ||
		cfg.Limits.MaxInputBytes != 100000 || cfg.Limits.MaxEstimatedCost != 60 ||
		cfg.Limits.InputCostPerMillion != 8 || cfg.Limits.OutputCostPerMillion != 28 {
		t.Errorf("Limits = %+v", cfg.Limits)
	}
}

func TestLoadRejectsInvalidLimits(t *testing.T) {
	clearEnv(t)
	path := writeConfigFile(t, `base_url: https://api.example.com
models: [m1]
api_key: k
contract_reviewed: true
limits:
  max_estimated_cost: 60
`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "max_estimated_cost") {
		t.Fatalf("Load error = %v, want invalid limits error", err)
	}
}
