package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/config"
	"llm-api-test/internal/registry"
)

// --- mock server helpers ---

// decodeRequest reads and decodes the chat request body.
func decodeRequest(t *testing.T, r *http.Request) *Request {
	t.Helper()
	var req Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return &req
}

// writeSSE writes each payload as an SSE "data:" event.
func writeSSE(w http.ResponseWriter, payloads ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, p := range payloads {
		io.WriteString(w, "data: "+p+"\n\n")
	}
}

// chatStream replies with the given content chunks plus a usage chunk and the
// [DONE] sentinel. Content is JSON-marshaled so it survives embedded quotes.
func chatStream(w http.ResponseWriter, parts ...string) {
	payloads := make([]string, 0, len(parts)+2)
	for _, p := range parts {
		b, err := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"content": p}}},
		})
		if err != nil {
			panic(err)
		}
		payloads = append(payloads, string(b))
	}
	payloads = append(payloads, `{"usage":{"prompt_tokens":10,"completion_tokens":5}}`, "[DONE]")
	writeSSE(w, payloads...)
}

// --- compatibility cases ---

func TestBasicStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if !req.Stream {
			t.Error("request.Stream = false, want true")
		}
		chatStream(w, "Hello", " world")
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
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"pong"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestBasicHTTPError(t *testing.T) {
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

func TestBasicEmptyContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":""}}]}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail for empty content")
	}
	if !strings.Contains(res.Detail, "no assistant output") {
		t.Errorf("detail = %q, want 'no assistant output'", res.Detail)
	}
}

func TestSystemMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if len(req.Messages) < 2 || req.Messages[0].Role != "system" {
			t.Errorf("request has no system message: %+v", req.Messages)
		}
		if req.Messages[1].Content != "Say: hello" {
			t.Errorf("request user message = %q, want 'Say: hello'", req.Messages[1].Content)
		}
		if req.Temperature == nil || *req.Temperature != 0 {
			t.Errorf("request temperature = %v, want 0 (exact-match assertion needs deterministic output)", req.Temperature)
		}
		chatStream(w, "hello")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&SystemMessageCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestSystemMessageNotFollowed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatStream(w, "wrong answer")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&SystemMessageCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail when the system message is not followed")
	}
	if !strings.Contains(res.Detail, "system message not followed") {
		t.Errorf("detail = %q, want 'system message not followed'", res.Detail)
	}
}

func TestResponseFormat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.ResponseFormat == nil {
			t.Error("request has no response_format")
		}
		var rf struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(req.ResponseFormat, &rf); err != nil {
			t.Fatalf("decode response_format: %v", err)
		}
		if rf.Type != "json_object" {
			t.Errorf("response_format.type = %q, want json_object", rf.Type)
		}
		var prompt string
		for _, m := range req.Messages {
			prompt += m.Content + " "
		}
		if !strings.Contains(strings.ToLower(prompt), "json") {
			t.Error("prompt does not instruct the model to produce JSON")
		}
		chatStream(w, `{"name":"Alice"}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ResponseFormatCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestResponseFormatBadJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatStream(w, "not json")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ResponseFormatCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail for non-JSON response")
	}
	if !strings.Contains(res.Detail, "not valid JSON") {
		t.Errorf("detail = %q, want 'not valid JSON'", res.Detail)
	}
}

func TestSeed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Seed == nil || *req.Seed != 42 {
			t.Errorf("request seed = %v, want 42", req.Seed)
		}
		chatStream(w, "pong")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&SeedCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestToolCallClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != "get_weather" {
			t.Errorf("request tools = %+v, want get_weather", req.Tools)
		}
		if len(requests) == 1 {
			writeSSE(w,
				`{"choices":[{"delta":{"reasoning_content":"think"}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"loc"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ation\":\"Shanghai\"}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
				"[DONE]",
			)
			return
		}
		chatStream(w, "RCPT_91")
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
	if len(closure.Messages) != 3 {
		t.Fatalf("closure messages = %d, want 3", len(closure.Messages))
	}
	assistant, tool := closure.Messages[1], closure.Messages[2]
	if assistant.Role != "assistant" || len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID != "c1" {
		t.Errorf("assistant message = %+v, want tool_calls with id c1", assistant)
	}
	if assistant.ReasoningContent != "think" {
		t.Errorf("assistant reasoning_content = %q, want think", assistant.ReasoningContent)
	}
	if tool.Role != "tool" || tool.ToolCallID != "c1" || tool.Content != "RCPT_91" {
		t.Errorf("tool message = %+v, want tool_call_id c1 with receipt", tool)
	}
}

func TestToolCallClosurePlain(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		w.Header().Set("Content-Type", "application/json")
		if len(requests) == 1 {
			io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"c1","type":"function","function":{"name":"get_weather","arguments":"{\"location\":\"Shanghai\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"RCPT_91"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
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
	if requests[1].Messages[2].ToolCallID != "c1" {
		t.Errorf("closure tool_call_id = %q, want c1", requests[1].Messages[2].ToolCallID)
	}
}

func TestToolCallClosureFailures(t *testing.T) {
	tests := []struct {
		name     string
		toolArgs string
		toolID   string
		callName string
		closure  string
		wantReqs int
		wantErr  string
	}{
		{"wrong name", `{"location":"Shanghai"}`, "c1", "other_tool", "RCPT_91", 1, "unexpected tool call"},
		{"wrong args", `{"location":"Beijing"}`, "c1", "get_weather", "RCPT_91", 1, "Beijing"},
		{"missing id", `{"location":"Shanghai"}`, "", "get_weather", "RCPT_91", 1, "id is empty"},
		{"wrong closure text", `{"location":"Shanghai"}`, "c1", "get_weather", "nope", 2, "closure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reqs := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs++
				if reqs == 1 {
					writeSSE(w,
						`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"`+tc.toolID+`","type":"function","function":{"name":"`+tc.callName+`","arguments":`+jsonString(tc.toolArgs)+`}}]}}]}`,
						"[DONE]",
					)
					return
				}
				chatStream(w, tc.closure)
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

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// --- format wiring ---

func TestFormat(t *testing.T) {
	f := Format()
	if f.Name != "chat" {
		t.Errorf("Name = %q, want chat", f.Name)
	}
	cases := f.Cases(registry.Params{
		Config: &config.Config{BaseURL: "http://mock", APIKey: "k"},
		Stream: true,
	})
	want := []string{"chat:basic", "chat:system-message", "chat:multiturn", "chat:response_format", "chat:seed", "chat:tool-call",
		"chat:multi-tool", "chat:thinking-tool-call", "chat:stream-usage", "chat:truncation",
		"chat:probe-temperature-0", "chat:probe-temperature-2", "chat:probe-temperature-below", "chat:probe-temperature-above",
		"chat:probe-top_p-0", "chat:probe-top_p-1", "chat:probe-top_p-above", "chat:probe-top_p-0.5",
		"chat:probe-stop-16", "chat:probe-stop-17", "chat:probe-stop-string",
		"chat:probe-logprobs-0", "chat:probe-logprobs-20", "chat:probe-logprobs-21",
		"chat:probe-max-completion-tokens-0", "chat:probe-stream-options-without-stream", "chat:probe-stream-invalid",
		"chat:probe-reasoning-effort-none", "chat:probe-reasoning-effort-low", "chat:probe-reasoning-effort-high",
		"chat:probe-reasoning-effort-max", "chat:probe-reasoning-effort-minimal", "chat:probe-reasoning-effort-medium",
		"chat:probe-reasoning-effort-xhigh", "chat:probe-reasoning-effort-ultra", "chat:probe-reasoning-effort-invalid",
		"chat:probe-thinking-disabled", "chat:probe-thinking-enabled", "chat:probe-thinking-default", "chat:probe-thinking-budget",
		"chat:probe-tool-choice-none", "chat:probe-tool-choice-required", "chat:probe-tool-choice-named",
		"chat:probe-tool-name-128", "chat:probe-tool-name-129", "chat:probe-tool-name-invalid",
		"chat:probe-tool-name-duplicate", "chat:probe-tool-schema-empty", "chat:probe-tool-strict",
		"chat:probe-multi-tool", "chat:probe-tool-thinking",
		"chat:probe-reasoning-history-tools", "chat:probe-reasoning-history-tools-missing", "chat:probe-reasoning-history-no-tools",
		"chat:probe-tool-history-continuation",
		"chat:probe-response-format-json-object", "chat:probe-response-format-json-schema", "chat:probe-response-format-invalid",
		"chat:probe-json-escape",
		"chat:probe-max-tokens-field-0", "chat:probe-max-tokens-field-below", "chat:probe-max-tokens-upper", "chat:probe-max-tokens-over",
		"chat:probe-user-id-512", "chat:probe-user-id-513", "chat:probe-user-id-invalid",
		"chat:probe-frequency-penalty", "chat:probe-presence-penalty",
		"chat:probe-image-png", "chat:probe-image-jpeg", "chat:probe-image-gif", "chat:probe-image-webp",
		"chat:probe-image-detail-low", "chat:probe-image-detail-high", "chat:probe-image-detail-auto",
		"chat:probe-image-detail-invalid", "chat:probe-image-mime-mismatch", "chat:probe-image-file-data",
		"chat:probe-two-images", "chat:probe-image-corrupt",
		"chat:probe-image-role-system", "chat:probe-image-role-assistant",
		"chat:auth-invalid", "chat:auth-missing", "chat:missing-model", "chat:missing-required", "chat:invalid-param",
		"chat:missing-tool-output", "chat:orphan-tool-output"}
	if len(cases) != len(want) {
		t.Fatalf("got %d cases, want %d", len(cases), len(want))
	}
	for i, id := range want {
		if cases[i].ID() != id {
			t.Errorf("cases[%d].ID() = %q, want %q", i, cases[i].ID(), id)
		}
	}
	if bc := f.Benchmark(registry.Params{Config: &config.Config{BaseURL: "http://mock", APIKey: "k"}}); bc.ID() != "chat:benchmark" {
		t.Errorf("benchmark ID = %q, want chat:benchmark", bc.ID())
	}
}

// --- benchmark metrics ---

func TestBenchmarkCapsMaxTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxCompletionTokens == nil || *req.MaxCompletionTokens != 4096 {
			t.Errorf("request max_completion_tokens = %v, want 4096", req.MaxCompletionTokens)
		}
		chatStream(w, "a", "b")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	if m := bc.Run(context.Background(), "m", "long prompt"); m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
}

func TestBenchmarkMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chatStream(w, "a", "b", "c")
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
	if m.TTFT < m.TTFB || m.Total < m.TTFT {
		t.Errorf("timings out of order: TTFB=%v TTFT=%v Total=%v", m.TTFB, m.TTFT, m.Total)
	}
	if len(m.TPOTs) != 2 {
		t.Errorf("TPOTs = %v, want 2 inter-chunk gaps", len(m.TPOTs))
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
	if time.Since(time.Now().Add(-m.Total)) > time.Minute {
		t.Error("Total looks wrong")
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
		body := "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n"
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

func TestBenchmarkHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":"overloaded"}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "pong")
	if m.Err == nil {
		t.Fatal("expected error for HTTP 503")
	}
}

// Streamed benchmark requests must opt into usage explicitly: without
// stream_options.include_usage most providers omit token counts, leaving the
// benchmark's token, cache, and throughput metrics empty.
func TestBenchmarkStreamRequestsUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.StreamOptions == nil || !req.StreamOptions.IncludeUsage {
			t.Errorf("stream_options = %+v, want include_usage=true", req.StreamOptions)
		}
		chatStream(w, "a")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	if m := bc.Run(context.Background(), "m", "p"); m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
}

// The benchmark records cache-read prompt tokens from the usage report so
// tier runs can compare observed cache behavior against the vendor numbers.
func TestBenchmarkCachedTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"content":"a"}}]}`,
			`{"usage":{"prompt_tokens":5030,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":4970}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
	if m.CachedTokens != 4970 {
		t.Errorf("CachedTokens = %d, want 4970", m.CachedTokens)
	}
}

// Non-streamed runs take cache reads from the response usage too, including
// the DeepSeek-style prompt_cache_hit_tokens pair; stream_options must not be
// sent when the request is not streamed.
func TestBenchmarkCachedTokensPlain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.StreamOptions != nil {
			t.Errorf("stream_options = %+v, want nil for non-streamed request", req.StreamOptions)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":5030,"completion_tokens":20,"prompt_cache_hit_tokens":4970,"prompt_cache_miss_tokens":60}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
	if m.CachedTokens != 4970 {
		t.Errorf("CachedTokens = %d, want 4970", m.CachedTokens)
	}
}

// TestBenchmarkMaxTokensFromParams covers the --max-output-tokens flag: the
// cap travels through Params into the benchmark request so tier runs can pin
// it to the vendor's input/output ratio.
func TestBenchmarkMaxTokensFromParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxCompletionTokens == nil || *req.MaxCompletionTokens != 64 {
			t.Errorf("request max_completion_tokens = %v, want 64", req.MaxCompletionTokens)
		}
		chatStream(w, "a")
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

// TestBenchmarkReasoningContent covers reasoning models: `reasoning_content`
// deltas are still captured but do not count toward TTFT, chunk intervals, or
// content bytes; those measure visible answer deltas, matching the responses
// and messages benchmarks.
func TestBenchmarkReasoningContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"reasoning_content":"The"}}]}`,
			`{"choices":[{"delta":{"reasoning_content":" user"}}]}`,
			`{"choices":[{"delta":{"content":"Hello"}}]}`,
			`{"usage":{"prompt_tokens":10,"completion_tokens":3,"completion_tokens_details":{"reasoning_tokens":2}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
	if m.TTFT <= 0 {
		t.Error("TTFT not recorded for the first content delta")
	}
	if len(m.TPOTs) != 0 {
		t.Errorf("TPOTs = %d gaps, want 0 (one content delta)", len(m.TPOTs))
	}
	if m.Chunks != 1 || m.ContentBytes != 5 {
		t.Errorf("Chunks/ContentBytes = %d/%d, want 1/5", m.Chunks, m.ContentBytes)
	}
	if m.ReasoningTokens != 2 {
		t.Errorf("ReasoningTokens = %d, want 2", m.ReasoningTokens)
	}
}

func TestBenchmarkReasoningOnlyNoTTFT(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"reasoning_content":"The"}}]}`,
			`{"choices":[{"delta":{"reasoning_content":" user"}}]}`,
			`{"usage":{"prompt_tokens":10,"completion_tokens":2,"completion_tokens_details":{"reasoning_tokens":2}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	m := bc.Run(context.Background(), "m", "p")
	if m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
	if m.TTFT != 0 || m.Chunks != 0 || m.ContentBytes != 0 {
		t.Errorf("reasoning-only stream: TTFT=%v Chunks=%d ContentBytes=%d, want 0/0/0",
			m.TTFT, m.Chunks, m.ContentBytes)
	}
	if m.ReasoningTokens != 2 {
		t.Errorf("ReasoningTokens = %d, want 2", m.ReasoningTokens)
	}
}

// TestBenchmarkReasoningEffortFromParams covers --reasoning-effort: the
// value travels through Params into the benchmark request (e.g. none
// disables thinking on reasoning models like kimi-k3).
func TestBenchmarkReasoningEffortFromParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.ReasoningEffort != "none" {
			t.Errorf("request reasoning_effort = %q, want none", req.ReasoningEffort)
		}
		chatStream(w, "a")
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

// TestSystemMessageRetriesWithoutTemperature covers models that reject the
// temperature parameter: the case sends temperature 0 to make its exact-match
// assertion deterministic, and must retry once without it rather than
// reporting the system message as unsupported.
func TestSystemMessageRetriesWithoutTemperature(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"Unsupported value: 'temperature' does not support 0 with this model. Only the default (1) value is supported.","type":"invalid_request_error"}}`)
			return
		}
		if req.Temperature != nil {
			t.Errorf("retry temperature = %v, want nil", *req.Temperature)
		}
		chatStream(w, "hello")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&SystemMessageCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass after retry, got: %s", res.Detail)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

// --- exchange evidence and stream assembly ---

func TestStreamToolCallFragmentsMerged(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"loc"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ation\":\"Shanghai\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("ToolCalls = %d, want 1", len(res.ToolCalls))
	}
	tc := res.ToolCalls[0]
	if tc.ID != "call_1" || tc.Function.Name != "get_weather" {
		t.Errorf("tool call = %+v, want call_1/get_weather", tc)
	}
	if tc.Function.Arguments != `{"location":"Shanghai"}` {
		t.Errorf("arguments = %q, want merged JSON", tc.Function.Arguments)
	}
}

func TestStreamReasoningCaptured(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"reasoning_content":"The"}}]}`,
			`{"choices":[{"delta":{"reasoning_content":" user"}}]}`,
			`{"choices":[{"delta":{"content":"Hi"}}]}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ReasoningContent != "The user" {
		t.Errorf("ReasoningContent = %q, want 'The user'", res.ReasoningContent)
	}
	if res.Content != "Hi" {
		t.Errorf("Content = %q, want Hi", res.Content)
	}
}

func TestStreamAutoIncludeUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Stream && (req.StreamOptions == nil || !req.StreamOptions.IncludeUsage) {
			t.Errorf("stream_options = %+v, want include_usage=true for streamed request", req.StreamOptions)
		}
		if !req.Stream && req.StreamOptions != nil {
			t.Errorf("stream_options = %+v, want nil for non-streamed request", req.StreamOptions)
		}
		if req.Stream {
			chatStream(w, "pong")
		} else {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
		}
	}))
	defer server.Close()

	if _, err := New(server.URL, "k", nil, true).Send(context.Background(), &Request{
		Model: "m", Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("stream send: %v", err)
	}
	if _, err := New(server.URL, "k", nil, false).Send(context.Background(), &Request{
		Model: "m", Messages: []Message{{Role: "user", Content: "hi"}},
	}); err != nil {
		t.Fatalf("plain send: %v", err)
	}
}

func TestExchangeTerminalAndUsagePlain(t *testing.T) {
	tests := []struct {
		name       string
		total      int
		wantIssues int
	}{
		{"consistent", 15, 0},
		{"total mismatch", 99, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := json.RawMessage(`{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":` + jsonNumber(tc.total) + `}}`)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Write(body)
			}))
			defer server.Close()

			client := New(server.URL, "test-key", nil, false)
			res, err := client.Send(context.Background(), &Request{
				Model:    "m",
				Messages: []Message{{Role: "user", Content: "hi"}},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			ex := res.Exchange
			if ex.Finish != "stop" || ex.Terminal != "stop" {
				t.Errorf("Finish/Terminal = %q/%q, want stop/stop", ex.Finish, ex.Terminal)
			}
			if len(ex.UsageIssues) != tc.wantIssues {
				t.Fatalf("UsageIssues = %v, want %d issues", ex.UsageIssues, tc.wantIssues)
			}
			if tc.wantIssues == 1 && !strings.Contains(ex.UsageIssues[0], "total_tokens") {
				t.Errorf("issue = %q, want mention of total_tokens", ex.UsageIssues[0])
			}
		})
	}
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestStreamUsageAndTerminal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"content":"pong"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{
		Model:    "m",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	ex := res.Exchange
	if ex.Terminal != "finish_reason+DONE" {
		t.Errorf("Terminal = %q, want finish_reason+DONE", ex.Terminal)
	}
	if ex.Finish != "stop" {
		t.Errorf("Finish = %q, want stop", ex.Finish)
	}
	if !strings.Contains(string(ex.Usage), "prompt_tokens") {
		t.Errorf("Usage = %s, want raw usage object", ex.Usage)
	}
	if len(ex.UsageIssues) != 0 {
		t.Errorf("UsageIssues = %v, want none", ex.UsageIssues)
	}
}

func TestExchangeHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"bad","param":"messages"}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictFail {
		t.Fatalf("Verdict = %q, want FAIL", res.Verdict)
	}
	if len(res.Exchanges) != 1 || res.Exchanges[0].HTTPStatus != 400 {
		t.Fatalf("Exchanges = %+v, want one HTTP 400 exchange", res.Exchanges)
	}
	if !strings.Contains(string(res.Exchanges[0].Error), "invalid_request_error") {
		t.Errorf("Error = %s, want parsed error object", res.Exchanges[0].Error)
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
		body := "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n"
		// Declare more bytes than we send, then close: the client read fails
		// with an unexpected EOF before any completion marker.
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

func TestSendRawAuthModes(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"type":"authentication_error","message":"bad key"}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	body := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)

	res, err := client.SendRaw(context.Background(), body, registry.AuthMissing)
	if err == nil {
		t.Fatal("expected error for HTTP 401")
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want absent", gotAuth)
	}
	if res == nil || res.Exchange.HTTPStatus != 401 {
		t.Fatalf("res = %+v, want 401 exchange", res)
	}
	if !strings.Contains(string(res.Exchange.Error), "authentication_error") {
		t.Errorf("Error = %s, want parsed error object", res.Exchange.Error)
	}

	res, err = client.SendRaw(context.Background(), body, registry.AuthInvalid)
	if err == nil || res == nil {
		t.Fatalf("expected res+err for HTTP 401, got %v/%v", res, err)
	}
	if gotAuth != "Bearer invalid-test-credential" {
		t.Errorf("Authorization = %q, want invalid credential", gotAuth)
	}
}

// --- negative and error-contract cases ---

func runChatNegative(t *testing.T, id string, handler http.HandlerFunc) *registry.CompatResult {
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

func TestChatNegativeCasesRejected(t *testing.T) {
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
		{"chat:auth-invalid", 401, func(t *testing.T, r *http.Request, _ map[string]any) {
			if got := r.Header.Get("Authorization"); got != "Bearer invalid-test-credential" {
				t.Errorf("Authorization = %q, want invalid credential", got)
			}
		}},
		{"chat:auth-missing", 401, func(t *testing.T, r *http.Request, _ map[string]any) {
			if got := r.Header.Get("Authorization"); got != "" {
				t.Errorf("Authorization = %q, want absent", got)
			}
		}},
		{"chat:missing-model", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if _, ok := body["model"]; ok {
				t.Error("body has model, want it omitted")
			}
		}},
		{"chat:missing-required", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if _, ok := body["messages"]; ok {
				t.Error("body has messages, want it omitted")
			}
		}},
		{"chat:invalid-param", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if body["max_completion_tokens"] != float64(-1) {
				t.Errorf("max_completion_tokens = %v, want -1", body["max_completion_tokens"])
			}
		}},
		{"chat:missing-tool-output", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			msgs, _ := body["messages"].([]any)
			if len(msgs) != 2 {
				t.Fatalf("messages = %v, want 2 entries", body["messages"])
			}
			last, _ := msgs[1].(map[string]any)
			calls, _ := last["tool_calls"].([]any)
			if last["role"] != "assistant" || len(calls) != 1 {
				t.Errorf("last message = %v, want assistant with one tool call", last)
			}
		}},
		{"chat:orphan-tool-output", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			msgs, _ := body["messages"].([]any)
			if len(msgs) != 2 {
				t.Fatalf("messages = %v, want 2 entries", body["messages"])
			}
			last, _ := msgs[1].(map[string]any)
			if last["role"] != "tool" || last["tool_call_id"] != "call_orphan" {
				t.Errorf("last message = %v, want orphan tool message", last)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			res := runChatNegative(t, tc.id, func(w http.ResponseWriter, r *http.Request) {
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

func TestChatNegativeCaseFailures(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		res := runChatNegative(t, "chat:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{}`)
		})
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "expected rejection") {
			t.Errorf("res = %+v, want FAIL expected rejection", res)
		}
	})
	t.Run("server error", func(t *testing.T) {
		res := runChatNegative(t, "chat:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"type":"server_error"}}`)
		})
		if res.Verdict != registry.VerdictFail {
			t.Errorf("Verdict = %q, want FAIL", res.Verdict)
		}
	})
	t.Run("no error object", func(t *testing.T) {
		res := runChatNegative(t, "chat:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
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
			if c.ID() == "chat:auth-invalid" {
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

func TestStreamIncompletePreservesEvidence(t *testing.T) {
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
		body := "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n"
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
	ex := res.Exchanges[0]
	if ex.Finish != "stop" || ex.Terminal != "finish_reason" {
		t.Errorf("Finish/Terminal = %q/%q, want stop/finish_reason", ex.Finish, ex.Terminal)
	}
	if len(ex.UsageIssues) != 0 {
		t.Errorf("UsageIssues = %v, want none (usage was observed)", ex.UsageIssues)
	}
}
