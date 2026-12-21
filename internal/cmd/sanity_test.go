package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/runner"
)

func sanityMockHandler(overrides map[string]string) http.HandlerFunc {
	answers := map[string]string{}
	for _, q := range cases.SanityQuestions() {
		answers[q.Prompt] = q.Expected
	}
	for p, a := range overrides {
		answers[p] = a
	}
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var req struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			json.Unmarshal(body, &req)
			prompt := ""
			if len(req.Messages) > 0 {
				prompt = req.Messages[0].Content
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11}}`, answers[prompt])
		case strings.HasSuffix(r.URL.Path, "/responses"):
			var req struct {
				Input string `json:"input"`
			}
			json.Unmarshal(body, &req)
			fmt.Fprintf(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":%q}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":1}}`, answers[req.Input])
		case strings.HasSuffix(r.URL.Path, "/messages"):
			var req struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			json.Unmarshal(body, &req)
			prompt := ""
			if len(req.Messages) > 0 {
				prompt = req.Messages[0].Content
			}
			fmt.Fprintf(w, `{"content":[{"type":"text","text":%q}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":1}}`, answers[prompt])
		default:
			http.NotFound(w, r)
		}
	}
}

func TestSanityRunAllFormats(t *testing.T) {
	server := httptest.NewServer(sanityMockHandler(nil))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "sanity.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "sanity")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if got := strings.Count(out, "sanity: 18/18 PASS"); got != 3 {
		t.Errorf("got %d passing format summaries, want 3\noutput:\n%s", got, out)
	}
	for _, want := range []string{"OpenAI Chat Completions (POST /v1/chat/completions) Sanity", "OpenAI Responses (POST /responses) Sanity", "Anthropic Messages (POST /v1/messages) Sanity", "sanity:arithmetic-01"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.SanityJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d reports, want 3 (chat + responses + messages)", len(reports))
	}
	for _, r := range reports {
		if !r.Support || r.Passed != 18 || r.Total != 18 || len(r.Cases) != 18 || len(r.Domains) != 6 {
			t.Errorf("report %s: support/passed/total/cases/domains = %v/%d/%d/%d/%d", r.APIFormat, r.Support, r.Passed, r.Total, len(r.Cases), len(r.Domains))
		}
		if r.Suite != runner.SanitySuite {
			t.Errorf("report %s suite = %q, want %q", r.APIFormat, r.Suite, runner.SanitySuite)
		}
	}
}

func TestSanityRunFailure(t *testing.T) {
	qs := cases.SanityQuestions()
	server := httptest.NewServer(sanityMockHandler(map[string]string{qs[0].Prompt: "0"}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "sanity.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "sanity", "--api-format", "chat")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "sanity: 17/18 PASS") || !strings.Contains(out, qs[0].ID) {
		t.Errorf("output missing failure summary or case\noutput:\n%s", out)
	}
	if strings.Contains(out, "Responses (POST /responses) Sanity") {
		t.Errorf("chat-only run printed another format\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.SanityJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v", err)
	}
	if len(reports) != 1 || reports[0].Support || reports[0].Cases[0].Verdict != "FAIL" {
		t.Errorf("report = %+v", reports)
	}
	if !strings.Contains(reports[0].Cases[0].Detail, "expected") || reports[0].Cases[0].Actual != "0" {
		t.Errorf("failing case = %+v, want detail with expected and actual 0", reports[0].Cases[0])
	}
}
