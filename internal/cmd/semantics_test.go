package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"llm-api-test/internal/runner"
)

// semanticsChatServer answers the 13 chat semantic observation requests:
// reasoning low/high return pinned answer 5268 with different reasoning
// tokens; temperature 0 and low top_p always answer "delta"; high temperature
// alternates "delta"/"echo".
func semanticsChatServer(t *testing.T, failTopP bool) *httptest.Server {
	t.Helper()
	var highTempCalls atomic.Int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if maxTokens, _ := body["max_tokens"].(float64); maxTokens == 4096 {
			effort, _ := body["reasoning_effort"].(string)
			reasoning, completion := 40, 50
			if effort == "high" {
				reasoning, completion = 70, 80
			}
			json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{"content": "5268", "reasoning_content": "think"}}},
				"usage": map[string]any{
					"prompt_tokens": 20, "completion_tokens": completion, "total_tokens": 20 + completion,
					"completion_tokens_details": map[string]any{"reasoning_tokens": reasoning},
				},
			})
			return
		}
		if _, ok := body["top_p"]; ok && failTopP {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"type":"server_error","message":"boom"}}`)
			return
		}
		content := "delta"
		if temp, _ := body["temperature"].(float64); temp == 1.0 {
			if _, hasTopP := body["top_p"]; !hasTopP {
				if highTempCalls.Add(1)%2 == 0 {
					content = "echo"
				}
			}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 1, "total_tokens": 11},
		})
	}))
}

func TestSemanticsCommand(t *testing.T) {
	server := semanticsChatServer(t, false)
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "semantics.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "semantics", "--api-format", "chat")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{"semantics-v1", "observation-only", "low answer_ok=true", "high_effort reasoning=more", "temp_high varies=true", "failed: 0/13"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.SemanticsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse semantics report: %v\n%s", err, data)
	}
	if len(reports) != 1 || reports[0].Suite != runner.SemanticsSuite || reports[0].APIFormat != "chat" {
		t.Fatalf("reports = %+v", reports)
	}
	if reports[0].Failed != 0 || len(reports[0].Calls) != 13 {
		t.Errorf("failed=%d calls=%d, want 0/13", reports[0].Failed, len(reports[0].Calls))
	}
	wantFacts := map[string]string{
		"low_answer_ok":         "true",
		"high_answer_ok":        "true",
		"low_output_tokens":     "50",
		"high_output_tokens":    "80",
		"low_reasoning_tokens":  "40",
		"high_reasoning_tokens": "70",
		"high_effort_reasoning": "more",
		"high_effort_output":    "more",
		"temp0_consistent":      "true",
		"temp0_distinct":        "1/3",
		"temp_high_varies":      "true",
		"top_p_low_consistent":  "true",
		"top_p_low_distinct":    "1/4",
	}
	for k, v := range wantFacts {
		if got := reports[0].Facts[k]; got != v {
			t.Errorf("fact %s = %q, want %q", k, got, v)
		}
	}
}

func TestSemanticsCommandRequestFailureExitsOne(t *testing.T) {
	server := semanticsChatServer(t, true)
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "semantics", "--api-format", "chat")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "failed: 4/13") {
		t.Errorf("output missing failed count:\n%s", out)
	}
	if !strings.Contains(out, "top_p: low consistent=n/a distinct=n/a") {
		t.Errorf("output missing top_p n/a after failures:\n%s", out)
	}
}

func TestSemanticsFlagValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	code, out := runRoot(t, "--config", cfg, "semantics", "--api-format", "nope")
	if code != 2 || !strings.Contains(out, "unknown --api-format") {
		t.Errorf("unknown api-format: code=%d output=%q", code, out)
	}
}
