package responses

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/config"
	"llm-api-test/internal/registry"
)

// --- mock server helpers ---

func decodeRequest(t *testing.T, r *http.Request) *Request {
	t.Helper()
	var req Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return &req
}

func writeSSE(w http.ResponseWriter, payloads ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, p := range payloads {
		io.WriteString(w, "data: "+p+"\n\n")
	}
}

// respStream replies with text deltas, a completed event with usage, and the
// [DONE] sentinel.
func respStream(w http.ResponseWriter, parts ...string) {
	payloads := make([]string, 0, len(parts)+2)
	for _, p := range parts {
		b, err := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": p})
		if err != nil {
			panic(err)
		}
		payloads = append(payloads, string(b))
	}
	payloads = append(payloads,
		`{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":5}}}`,
		"[DONE]")
	writeSSE(w, payloads...)
}

// --- compatibility cases ---

func TestBasicStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if !req.Stream {
			t.Error("request.Stream = false, want true")
		}
		respStream(w, "Hello", " world")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestBasicPlain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Stream {
			t.Error("request.Stream = true, want false")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"pong"}]}],"usage":{"input_tokens":3,"output_tokens":1}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

// TestBasicStreamResponseFailed covers the streamed error path: the Responses
// API reports a failed generation in-band as response.failed under an HTTP 200
// status, with no output text at all. The case must surface the upstream
// message instead of reporting an empty response.
func TestBasicStreamResponseFailed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"response.created","response":{"status":"queued"}}`,
			`{"type":"response.in_progress","response":{"status":"in_progress"}}`,
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"InvalidParameter","message":"<400> InternalError.Algo.InvalidParameter: Agent capabilities are not enabled for the current model."}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail for a streamed response.failed event")
	}
	if !strings.Contains(res.Detail, "Agent capabilities are not enabled") {
		t.Errorf("detail = %q, want the upstream error message", res.Detail)
	}
}

func TestInstructions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Instructions == nil || *req.Instructions != "Reply with exactly: hello" {
			t.Errorf("request instructions = %v, want 'Reply with exactly: hello'", req.Instructions)
		}
		if req.Input != "Say: hello" {
			t.Errorf("request input = %q, want 'Say: hello'", req.Input)
		}
		if req.Temperature == nil || *req.Temperature != 0 {
			t.Errorf("request temperature = %v, want 0 (exact-match assertion needs deterministic output)", req.Temperature)
		}
		respStream(w, "hello")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&InstructionsCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestReasoning(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Reasoning == nil || req.Reasoning.Effort != "high" || req.Reasoning.Summary != "concise" {
			t.Errorf("request reasoning = %+v, want effort=high summary=concise", req.Reasoning)
		}
		respStream(w, "pong")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ReasoningCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestTextFormat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Text == nil || req.Text.Format == nil {
			t.Error("request has no text.format")
		}
		respStream(w, `{"name":"Alice"}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&TextFormatCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestTextFormatBadJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respStream(w, "not json")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&TextFormatCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail for non-JSON response")
	}
	if !strings.Contains(res.Detail, "not schema-conformant") {
		t.Errorf("detail = %q, want 'not schema-conformant'", res.Detail)
	}
}

func TestVerbosity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Text == nil || req.Text.Verbosity != "low" {
			t.Errorf("request text = %+v, want verbosity=low", req.Text)
		}
		respStream(w, "pong")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&VerbosityCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestPromptCacheKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.PromptCacheKey != "test-cache-key" {
			t.Errorf("request prompt_cache_key = %q, want test-cache-key", req.PromptCacheKey)
		}
		respStream(w, "pong")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&PromptCacheKeyCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestToolCallClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(req.Tools) != 1 || req.Tools[0].Name != "get_weather" {
			t.Errorf("request tools = %+v, want get_weather", req.Tools)
		}
		if len(requests) == 1 {
			writeSSE(w,
				`{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","call_id":"call_9","name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
				`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
				"[DONE]",
			)
			return
		}
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"RCPT_91"}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ToolCallCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 2 {
		t.Fatalf("Exchanges = %d, want 2", len(res.Exchanges))
	}
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	closure := requests[1]
	if closure.ToolChoice != "none" {
		t.Errorf("closure tool_choice = %q, want none", closure.ToolChoice)
	}
	items, ok := closure.Input.([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("closure input = %#v, want 3 items", closure.Input)
	}
	user := items[0].(map[string]any)
	if user["role"] != "user" || user["content"] != cases.ToolClosurePrompt {
		t.Errorf("first input item = %v, want user message with closure prompt", user)
	}
	callItem := items[1].(map[string]any)
	if callItem["type"] != "function_call" || callItem["call_id"] != "call_9" {
		t.Errorf("call item = %v, want function_call with call_id call_9", callItem)
	}
	outItem := items[2].(map[string]any)
	if outItem["type"] != "function_call_output" || outItem["call_id"] != "call_9" || outItem["output"] != "RCPT_91" {
		t.Errorf("output item = %v, want function_call_output with receipt", outItem)
	}
}

func TestToolCallClosurePlain(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		w.Header().Set("Content-Type", "application/json")
		if len(requests) == 1 {
			io.WriteString(w, `{"output":[{"type":"function_call","id":"fc_1","call_id":"call_9","name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
			return
		}
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"RCPT_91"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&ToolCallCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 2 || len(requests) != 2 {
		t.Fatalf("exchanges/requests = %d/%d, want 2/2", len(res.Exchanges), len(requests))
	}
	items, ok := requests[1].Input.([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("closure input = %#v, want 3 items", requests[1].Input)
	}
	if items[1].(map[string]any)["call_id"] != "call_9" || items[2].(map[string]any)["type"] != "function_call_output" {
		t.Errorf("closure items = %#v, want replayed call_9 and output item", items)
	}
}

func TestToolCallClosureFailures(t *testing.T) {
	tests := []struct {
		name     string
		callID   string
		args     string
		callName string
		closure  string
		wantReqs int
		wantErr  string
	}{
		{"wrong name", "call_9", `{"location":"Shanghai"}`, "other_tool", "RCPT_91", 1, "unexpected function call"},
		{"wrong args", "call_9", `{"location":"Beijing"}`, "get_weather", "RCPT_91", 1, "Beijing"},
		{"missing id", "", `{"location":"Shanghai"}`, "get_weather", "RCPT_91", 1, "id is empty"},
		{"wrong closure text", "call_9", `{"location":"Shanghai"}`, "get_weather", "nope", 2, "closure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reqs := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs++
				if reqs == 1 {
					writeSSE(w,
						`{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","call_id":"`+tc.callID+`","name":"`+tc.callName+`","arguments":`+jsonString(tc.args)+`}}`,
						`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
						"[DONE]",
					)
					return
				}
				writeSSE(w,
					`{"type":"response.output_text.delta","delta":"`+tc.closure+`"}`,
					`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
					"[DONE]",
				)
			}))
			defer server.Close()
			client := New(server.URL, "test-key", nil, true)
			res := (&ToolCallCase{client: client}).Run(context.Background(), "m")
			if res.Verdict != registry.VerdictFail {
				t.Fatalf("Verdict = %q, want FAIL (detail %s)", res.Verdict, res.Detail)
			}
			if !strings.Contains(res.Detail, tc.wantErr) {
				t.Errorf("Detail = %q, want %q", res.Detail, tc.wantErr)
			}
			if reqs != tc.wantReqs {
				t.Errorf("requests = %d, want %d", reqs, tc.wantReqs)
			}
		})
	}
}

// --- format wiring ---

func TestFormat(t *testing.T) {
	f := Format()
	if f.Name != "responses" {
		t.Errorf("Name = %q, want responses", f.Name)
	}
	cases := f.Cases(registry.Params{
		Config: &config.Config{BaseURL: "http://mock", APIKey: "k"},
		Stream: true,
	})
	want := []string{
		"responses:basic", "responses:instructions", "responses:multiturn", "responses:reasoning",
		"responses:text.format", "responses:text.verbosity", "responses:prompt_cache_key",
		"responses:tool-call", "responses:multi-tool", "responses:thinking-tool-call", "responses:stream-usage", "responses:truncation",
		"responses:probe-temperature-0", "responses:probe-temperature-2", "responses:probe-temperature-below", "responses:probe-temperature-above",
		"responses:probe-top_p-0", "responses:probe-top_p-1", "responses:probe-top_p-above",
		"responses:probe-top_p-0.5", "responses:probe-stream-invalid",
		"responses:probe-max-tokens-0",
		"responses:probe-reasoning-effort-none", "responses:probe-reasoning-effort-low", "responses:probe-reasoning-effort-high",
		"responses:probe-reasoning-effort-max", "responses:probe-reasoning-effort-minimal", "responses:probe-reasoning-effort-medium",
		"responses:probe-reasoning-effort-xhigh", "responses:probe-reasoning-effort-ultra", "responses:probe-reasoning-effort-invalid",
		"responses:probe-reasoning-summary-auto", "responses:probe-reasoning-default", "responses:probe-thinking-budget",
		"responses:probe-text-format-text", "responses:probe-text-format-json-object", "responses:probe-text-format-json-schema",
		"responses:probe-text-format-invalid", "responses:probe-json-escape", "responses:probe-text-verbosity-low",
		"responses:probe-top-logprobs-0", "responses:probe-top-logprobs-20", "responses:probe-top-logprobs-21",
		"responses:probe-max-tokens-below",
		"responses:probe-tool-choice-none", "responses:probe-tool-choice-required", "responses:probe-tool-choice-named",
		"responses:probe-tool-thinking-required",
		"responses:probe-tool-name-128", "responses:probe-tool-name-129", "responses:probe-tool-name-invalid",
		"responses:probe-tool-name-duplicate", "responses:probe-multi-tool",
		"responses:probe-reasoning-history-tools", "responses:probe-reasoning-history-tools-missing",
		"responses:probe-reasoning-history-no-tools", "responses:probe-tool-history-continuation",
		"responses:probe-custom-apply-patch", "responses:probe-custom-unknown", "responses:probe-builtin-web-search",
		"responses:probe-compat-previous-response-id", "responses:probe-compat-conversation", "responses:probe-compat-metadata",
		"responses:probe-compat-include", "responses:probe-compat-prompt", "responses:probe-compat-truncation",
		"responses:probe-compat-service-tier", "responses:probe-compat-safety-identifier",
		"responses:probe-compat-prompt-cache-key", "responses:probe-compat-prompt-cache-retention",
		"responses:probe-compat-context-management", "responses:probe-compat-stream-options",
		"responses:probe-compat-parallel-tool-calls", "responses:probe-compat-max-tool-calls",
		"responses:probe-user-512", "responses:probe-user-513", "responses:probe-user-invalid",
		"responses:probe-image-png", "responses:probe-image-jpeg", "responses:probe-image-gif", "responses:probe-image-webp",
		"responses:probe-image-detail-low", "responses:probe-image-detail-high", "responses:probe-image-detail-auto",
		"responses:probe-image-detail-invalid", "responses:probe-image-developer-role", "responses:probe-image-mime-mismatch",
		"responses:probe-image-missing-source", "responses:probe-image-two-sources", "responses:probe-two-images",
		"responses:probe-image-corrupt", "responses:probe-image-role-system", "responses:probe-image-role-assistant",
		"responses:auth-invalid", "responses:auth-missing", "responses:missing-model",
		"responses:missing-required", "responses:invalid-param",
		"responses:missing-tool-output", "responses:orphan-tool-output",
	}
	if len(cases) != len(want) {
		t.Fatalf("got %d cases, want %d", len(cases), len(want))
	}
	for i, id := range want {
		if cases[i].ID() != id {
			t.Errorf("cases[%d].ID() = %q, want %q", i, cases[i].ID(), id)
		}
	}
	if bc := f.Benchmark(registry.Params{Config: &config.Config{BaseURL: "http://mock", APIKey: "k"}}); bc.ID() != "responses:benchmark" {
		t.Errorf("benchmark ID = %q, want responses:benchmark", bc.ID())
	}
}

// --- benchmark metrics ---

func TestBenchmarkCapsMaxTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxOutputTokens == nil || *req.MaxOutputTokens != 4096 {
			t.Errorf("request max_output_tokens = %v, want 4096", req.MaxOutputTokens)
		}
		respStream(w, "a", "b")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	if m := bc.Run(context.Background(), "m", "long prompt"); m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
}

// TestBenchmarkMaxTokensFromParams covers --max-output-tokens for responses:
// the cap travels through Params into the benchmark request.
func TestBenchmarkMaxTokensFromParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxOutputTokens == nil || *req.MaxOutputTokens != 64 {
			t.Errorf("request max_output_tokens = %v, want 64", req.MaxOutputTokens)
		}
		respStream(w, "a")
	}))
	defer server.Close()

	bc := Format().Benchmark(registry.Params{
		Config:          &config.Config{BaseURL: server.URL, APIKey: "k"},
		Stream:          true,
		MaxOutputTokens: 64,
	})
	if m := bc.Run(context.Background(), "m", "p"); m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
}

// TestBenchmarkReasoningEffortFromParams covers --reasoning-effort for
// responses: the value travels through Params into reasoning.effort.
func TestBenchmarkReasoningEffortFromParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Reasoning == nil || req.Reasoning.Effort != "none" {
			t.Errorf("request reasoning = %+v, want effort none", req.Reasoning)
		}
		respStream(w, "a")
	}))
	defer server.Close()

	bc := Format().Benchmark(registry.Params{
		Config:          &config.Config{BaseURL: server.URL, APIKey: "k"},
		Stream:          true,
		ReasoningEffort: "none",
	})
	if m := bc.Run(context.Background(), "m", "p"); m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
}

func TestBenchmarkMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respStream(w, "a", "b", "c")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "pong")
	if m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
	if m.TTFB <= 0 || m.TTFT <= 0 || m.Total <= 0 {
		t.Errorf("timings not recorded: TTFB=%v TTFT=%v Total=%v", m.TTFB, m.TTFT, m.Total)
	}
	if len(m.TPOTs) != 2 {
		t.Errorf("TPOTs = %d, want 2 inter-chunk gaps", len(m.TPOTs))
	}
	if m.Chunks != 3 || m.ContentBytes != 3 {
		t.Errorf("Chunks/ContentBytes = %d/%d, want 3/3", m.Chunks, m.ContentBytes)
	}
	if m.CompletionTokens != 5 || m.PromptTokens != 10 {
		t.Errorf("tokens = %d/%d, want 5/10", m.CompletionTokens, m.PromptTokens)
	}
	if m.Content != "abc" {
		t.Errorf("Content = %q, want abc", m.Content)
	}
}

// A request that fails mid-stream keeps the timings it already observed.
func TestBenchmarkPreservesPartialMetricsOnStreamError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer is not a hijacker")
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		body := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hi\"}\n\n"
		io.WriteString(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: 9999\r\n\r\n"+body)
		buf.Flush()
		conn.Close()
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err == nil {
		t.Fatal("expected a stream error")
	}
	if m.TTFB <= 0 || m.TTFT <= 0 || m.Total <= 0 {
		t.Errorf("partial timings lost: TTFB=%v TTFT=%v Total=%v", m.TTFB, m.TTFT, m.Total)
	}
}

func TestHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"unsupported field"}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail")
	}
	if !strings.Contains(res.Detail, "HTTP 400") {
		t.Errorf("detail = %q, want mention of HTTP 400", res.Detail)
	}
}

// TestTextFormatStrictSchema covers the strict-mode schema requirement: with
// strict:true the provider requires additionalProperties:false on every object
// and rejects the request without it.
func TestTextFormatStrictSchema(t *testing.T) {
	var format struct {
		Strict bool `json:"strict"`
		Schema struct {
			AdditionalProperties *bool `json:"additionalProperties"`
		} `json:"schema"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Text == nil {
			t.Error("request has no text")
			return
		}
		if err := json.Unmarshal(req.Text.Format, &format); err != nil {
			t.Errorf("decode text.format: %v", err)
			return
		}
		respStream(w, `{"name":"Alice"}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	if res := (&TextFormatCase{client: client}).Run(context.Background(), "m"); !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if !format.Strict {
		t.Error("text.format.strict = false, want true")
	}
	if format.Schema.AdditionalProperties == nil || *format.Schema.AdditionalProperties {
		t.Error("schema.additionalProperties missing or true; strict mode requires it to be false")
	}
}

// TestTextFormatPromptMentionsJSON covers the provider requirement that the
// prompt contain the word "json" when a JSON response format is requested:
// Qwen-family upstreams reject the request otherwise.
func TestTextFormatPromptMentionsJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		input, _ := req.Input.(string)
		if !strings.Contains(strings.ToLower(input), "json") {
			t.Errorf("request input = %q, want it to mention json", req.Input)
		}
		respStream(w, `{"name":"Alice"}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	if res := (&TextFormatCase{client: client}).Run(context.Background(), "m"); !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

// TestInstructionsRetriesWithoutTemperature covers models that reject the
// temperature parameter: the case sends temperature 0 to make its exact-match
// assertion deterministic, and must retry once without it rather than
// reporting the instructions feature as unsupported.
func TestInstructionsRetriesWithoutTemperature(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"Unsupported parameter: 'temperature' is not supported with this model.","type":"invalid_request_error"}}`)
			return
		}
		if req.Temperature != nil {
			t.Errorf("retry temperature = %v, want nil", *req.Temperature)
		}
		respStream(w, "hello")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&InstructionsCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass after retry, got: %s", res.Detail)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

// --- exchange evidence, replay data and auth modes ---

func TestInputItemListMarshals(t *testing.T) {
	req := &Request{
		Model: "m",
		Input: []json.RawMessage{cases.MustJSON(map[string]any{"role": "user", "content": "hi"})},
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	items, ok := decoded["input"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("input = %#v, want one-item list", decoded["input"])
	}
	item := items[0].(map[string]any)
	if item["role"] != "user" || item["content"] != "hi" {
		t.Errorf("item = %#v, want user/hi", item)
	}
}

func TestStreamToolCallCallIDAndOutputItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","call_id":"call_9","name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{Model: "m", Input: "hi"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].CallID != "call_9" {
		t.Fatalf("ToolCalls = %+v, want one call with call_9", res.ToolCalls)
	}
	if len(res.OutputItems) != 1 || !strings.Contains(string(res.OutputItems[0]), "call_9") {
		t.Errorf("OutputItems = %s, want raw item with call_9", res.OutputItems)
	}
}

func TestExchangeTerminalAndUsage(t *testing.T) {
	tests := []struct {
		name       string
		events     []string
		wantFinish string
		wantIssues int
	}{
		{
			"consistent",
			[]string{
				`{"type":"response.output_text.delta","delta":"pong"}`,
				`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
			},
			"completed", 0,
		},
		{
			"missing usage",
			[]string{
				`{"type":"response.output_text.delta","delta":"pong"}`,
				`{"type":"response.completed","response":{"status":"completed"}}`,
			},
			"completed", 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeSSE(w, tc.events...)
			}))
			defer server.Close()

			client := New(server.URL, "test-key", nil, true)
			res, err := client.Send(context.Background(), &Request{Model: "m", Input: "hi"})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			ex := res.Exchange
			if ex.Terminal != "response.completed" {
				t.Errorf("Terminal = %q, want response.completed", ex.Terminal)
			}
			if ex.Finish != tc.wantFinish {
				t.Errorf("Finish = %q, want %q", ex.Finish, tc.wantFinish)
			}
			if len(ex.UsageIssues) != tc.wantIssues {
				t.Fatalf("UsageIssues = %v, want %d", ex.UsageIssues, tc.wantIssues)
			}
			if tc.wantIssues == 1 && !strings.Contains(ex.UsageIssues[0], "usage missing") {
				t.Errorf("issue = %q, want usage missing", ex.UsageIssues[0])
			}
		})
	}
}

func TestResponseFailedExchange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"response.failed","response":{"status":"failed","error":{"code":"InvalidParameter","message":"bad param"}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictFail {
		t.Fatalf("Verdict = %q, want FAIL", res.Verdict)
	}
	if len(res.Exchanges) != 1 || !strings.Contains(string(res.Exchanges[0].Error), "InvalidParameter") {
		t.Errorf("Exchanges = %+v, want error object with InvalidParameter", res.Exchanges)
	}
}

func TestTransportErrorInconclusive(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()

	client := New(url, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictInconclusive {
		t.Fatalf("Verdict = %q, want INCONCLUSIVE (detail %s)", res.Verdict, res.Detail)
	}
	if len(res.Exchanges) != 1 || !res.Exchanges[0].Incomplete {
		t.Errorf("Exchanges = %+v, want one incomplete exchange", res.Exchanges)
	}
}

func TestSendRawAuthModes(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"type":"authentication_error","message":"bad key"}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	body := []byte(`{"model":"m","input":"hi"}`)
	res, err := client.SendRaw(context.Background(), body, registry.AuthMissing)
	if err == nil || res == nil {
		t.Fatalf("expected res+err for HTTP 401, got %v/%v", res, err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want absent", gotAuth)
	}
	if res.Exchange.HTTPStatus != 401 || !strings.Contains(string(res.Exchange.Error), "authentication_error") {
		t.Errorf("Exchange = %+v, want 401 with parsed error", res.Exchange)
	}
	_, _ = client.SendRaw(context.Background(), body, registry.AuthInvalid)
	if gotAuth != "Bearer invalid-test-credential" {
		t.Errorf("Authorization = %q, want invalid credential", gotAuth)
	}
}

func TestStreamIncompleteOnReadError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer is not a hijacker")
			return
		}
		conn, buf, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		body := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hi\"}\n\n"
		io.WriteString(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: 9999\r\n\r\n"+body)
		buf.Flush()
		conn.Close()
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictInconclusive {
		t.Fatalf("Verdict = %q, want INCONCLUSIVE (detail %s)", res.Verdict, res.Detail)
	}
	if len(res.Exchanges) != 1 || !res.Exchanges[0].Incomplete {
		t.Errorf("Exchanges = %+v, want one incomplete exchange", res.Exchanges)
	}
}

// --- negative and error-contract cases ---

func runResponsesNegative(t *testing.T, id string, handler http.HandlerFunc) *registry.CompatResult {
	t.Helper()
	server := httptest.NewServer(handler)
	defer server.Close()
	for _, c := range negativeCases(New(server.URL, "test-key", nil, true)) {
		if c.ID() == id {
			return c.Run(context.Background(), "m")
		}
	}
	t.Fatalf("negative case %s not found", id)
	return nil
}

func TestResponsesNegativeCasesRejected(t *testing.T) {
	for _, c := range negativeCases(New("http://unused", "test-key", nil, true)) {
		if c.Intent() != registry.IntentNegative {
			t.Errorf("%s intent = %q, want negative", c.ID(), c.Intent())
		}
	}
	tests := []struct {
		id     string
		status int
		check  func(t *testing.T, r *http.Request, body map[string]any)
	}{
		{"responses:auth-invalid", 401, func(t *testing.T, r *http.Request, _ map[string]any) {
			if got := r.Header.Get("Authorization"); got != "Bearer invalid-test-credential" {
				t.Errorf("Authorization = %q, want invalid credential", got)
			}
		}},
		{"responses:auth-missing", 401, func(t *testing.T, r *http.Request, _ map[string]any) {
			if got := r.Header.Get("Authorization"); got != "" {
				t.Errorf("Authorization = %q, want absent", got)
			}
		}},
		{"responses:missing-model", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if _, ok := body["model"]; ok {
				t.Error("body has model, want it omitted")
			}
		}},
		{"responses:missing-required", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if _, ok := body["input"]; ok {
				t.Error("body has input, want it omitted")
			}
		}},
		{"responses:invalid-param", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if body["max_output_tokens"] != float64(-1) {
				t.Errorf("max_output_tokens = %v, want -1", body["max_output_tokens"])
			}
		}},
		{"responses:missing-tool-output", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			items, _ := body["input"].([]any)
			if len(items) != 1 {
				t.Fatalf("input = %v, want 1 item", body["input"])
			}
			item, _ := items[0].(map[string]any)
			if item["type"] != "function_call" || item["call_id"] != "call_missing" {
				t.Errorf("input item = %v, want function_call call_missing", item)
			}
		}},
		{"responses:orphan-tool-output", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			items, _ := body["input"].([]any)
			if len(items) != 1 {
				t.Fatalf("input = %v, want 1 item", body["input"])
			}
			item, _ := items[0].(map[string]any)
			if item["type"] != "function_call_output" || item["call_id"] != "call_orphan" {
				t.Errorf("input item = %v, want function_call_output call_orphan", item)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			res := runResponsesNegative(t, tc.id, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode body: %v", err)
				}
				if tc.check != nil {
					tc.check(t, r, body)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"bad"}}`)
			})
			if res.Verdict != registry.VerdictPass {
				t.Fatalf("Verdict = %q, want PASS (detail %s)", res.Verdict, res.Detail)
			}
			if !strings.Contains(res.Detail, "rejected as expected") {
				t.Errorf("Detail = %q, want rejected as expected", res.Detail)
			}
		})
	}
}

func TestResponsesNegativeCaseFailures(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		res := runResponsesNegative(t, "responses:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{}`)
		})
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "expected rejection") {
			t.Errorf("res = %+v, want FAIL expected rejection", res)
		}
	})
	t.Run("server error", func(t *testing.T) {
		res := runResponsesNegative(t, "responses:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"type":"server_error"}}`)
		})
		if res.Verdict != registry.VerdictFail {
			t.Errorf("Verdict = %q, want FAIL", res.Verdict)
		}
	})
	t.Run("no error object", func(t *testing.T) {
		res := runResponsesNegative(t, "responses:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, "<html>bad</html>")
		})
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "without error object") {
			t.Errorf("res = %+v, want FAIL without error object", res)
		}
	})
	t.Run("transport error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := server.URL
		server.Close()
		for _, c := range negativeCases(New(url, "test-key", nil, true)) {
			if c.ID() == "responses:auth-invalid" {
				res := c.Run(context.Background(), "m")
				if res.Verdict != registry.VerdictInconclusive {
					t.Fatalf("Verdict = %q, want INCONCLUSIVE (detail %s)", res.Verdict, res.Detail)
				}
				return
			}
		}
		t.Fatal("case not found")
	})
}
