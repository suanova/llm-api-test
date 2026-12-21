package messages

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

// msgStream replies with a text stream plus usage.
func msgStream(w http.ResponseWriter, parts ...string) {
	events := []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
		`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
	}
	for _, p := range parts {
		b, err := json.Marshal(map[string]any{
			"type":  "content_block_delta",
			"delta": map[string]any{"type": "text_delta", "text": p},
		})
		if err != nil {
			panic(err)
		}
		events = append(events, string(b))
	}
	events = append(events,
		`{"type":"content_block_stop"}`,
		`{"type":"message_delta","usage":{"input_tokens":10,"output_tokens":5}}`,
		`{"type":"message_stop"}`)
	writeSSE(w, events...)
}

// --- compatibility cases ---

func TestBasicStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if !req.Stream {
			t.Error("request.Stream = false, want true")
		}
		msgStream(w, "Hello", " world")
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
		if r.Header.Get("x-api-key") != "test-key" {
			t.Errorf("x-api-key = %q, want test-key", r.Header.Get("x-api-key"))
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"pong"}],"usage":{"input_tokens":3,"output_tokens":1}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestSystem(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if len(req.System) != 1 || req.System[0].Text != "Reply with exactly: hello" {
			t.Errorf("request system = %+v, want 'Reply with exactly: hello'", req.System)
		}
		if len(req.Messages) != 1 || req.Messages[0].Content != "Say: hello" {
			t.Errorf("request user message = %+v, want 'Say: hello'", req.Messages)
		}
		if req.Temperature == nil || *req.Temperature != 0 {
			t.Errorf("request temperature = %v, want 0 (exact-match assertion needs deterministic output)", req.Temperature)
		}
		msgStream(w, "hello")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&SystemCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

// TestSystemTrimsWhitespace covers providers that wrap the exact-match reply
// in blank lines; the assertion must compare trimmed content, matching the
// chat system-message case.
func TestSystemTrimsWhitespace(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgStream(w, "\n\nhello")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&SystemCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestThinking(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.Thinking == nil || req.Thinking.Type != "enabled" || req.Thinking.BudgetTokens != 1024 {
			t.Errorf("request thinking = %+v, want enabled/1024", req.Thinking)
		}
		if req.MaxTokens != 4096 {
			t.Errorf("request max_tokens = %d, want 4096 (budget_tokens must stay below it)", req.MaxTokens)
		}
		msgStream(w, "pong")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ThinkingCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestCacheControl(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if len(req.System) != 1 || req.System[0].CacheControl == nil ||
			req.System[0].CacheControl.Type != "ephemeral" {
			t.Errorf("request system = %+v, want cache_control ephemeral", req.System)
		}
		msgStream(w, "pong")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&CacheControlCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
}

func TestToolUseClosure(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(req.Tools) != 1 || req.Tools[0].Name != "get_weather" {
			t.Errorf("request tools = %+v, want get_weather", req.Tools)
		}
		if len(requests) == 1 {
			writeSSE(w,
				`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig1"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu1","name":"get_weather","input":{}}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"location\":\"Shanghai\"}"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
				`{"type":"message_stop"}`,
			)
			return
		}
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"RCPT_91"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&ToolUseCase{client: client}).Run(context.Background(), "m")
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
	if string(closure.ToolChoice) != `{"type":"none"}` {
		t.Errorf("closure tool_choice = %s, want {\"type\":\"none\"}", closure.ToolChoice)
	}
	if len(closure.Messages) != 3 {
		t.Fatalf("closure messages = %d, want 3", len(closure.Messages))
	}
	assistant, user := closure.Messages[1], closure.Messages[2]
	if assistant.Role != "assistant" {
		t.Fatalf("assistant role = %q", assistant.Role)
	}
	assistantBlocks, ok := assistant.Content.([]any)
	if !ok {
		t.Fatalf("assistant content = %#v, want block list", assistant.Content)
	}
	var sawThinking, sawToolUse bool
	for _, b := range assistantBlocks {
		bm, ok := b.(map[string]any)
		if !ok {
			continue
		}
		switch bm["type"] {
		case "thinking":
			if bm["signature"] == "sig1" {
				sawThinking = true
			}
		case "tool_use":
			if bm["id"] == "tu1" {
				sawToolUse = true
			}
		}
	}
	if !sawThinking || !sawToolUse {
		t.Errorf("assistant blocks = %#v, want thinking(sig1) and tool_use(tu1)", assistantBlocks)
	}
	userBlocks, ok := user.Content.([]any)
	if !ok || len(userBlocks) != 1 {
		t.Fatalf("user content = %#v, want one tool_result block", user.Content)
	}
	tr := userBlocks[0].(map[string]any)
	if tr["type"] != "tool_result" || tr["tool_use_id"] != "tu1" || tr["content"] != "RCPT_91" {
		t.Errorf("tool_result = %v, want tool_use_id tu1 with receipt", tr)
	}
}

func TestToolUseClosurePlain(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		w.Header().Set("Content-Type", "application/json")
		if len(requests) == 1 {
			io.WriteString(w, `{"content":[{"type":"tool_use","id":"tu1","name":"get_weather","input":{"location":"Shanghai"}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":5}}`)
			return
		}
		io.WriteString(w, `{"content":[{"type":"text","text":"RCPT_91"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, false)
	res := (&ToolUseCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 2 || len(requests) != 2 {
		t.Fatalf("exchanges/requests = %d/%d, want 2/2", len(res.Exchanges), len(requests))
	}
	assistant := requests[1].Messages[1]
	blocks, ok := assistant.Content.([]any)
	if !ok || len(blocks) != 1 {
		t.Fatalf("assistant content = %#v, want one replayed tool_use block", assistant.Content)
	}
	if blocks[0].(map[string]any)["id"] != "tu1" {
		t.Errorf("assistant block = %v, want tool_use tu1", blocks[0])
	}
}

func TestToolUseClosureFailures(t *testing.T) {
	tests := []struct {
		name     string
		callID   string
		args     string
		callName string
		closure  string
		wantReqs int
		wantErr  string
	}{
		{"wrong name", "tu1", `{"location":"Shanghai"}`, "other_tool", "RCPT_91", 1, "unexpected tool use"},
		{"wrong args", "tu1", `{"location":"Beijing"}`, "get_weather", "RCPT_91", 1, "Beijing"},
		{"missing id", "", `{"location":"Shanghai"}`, "get_weather", "RCPT_91", 1, "id is empty"},
		{"wrong closure text", "tu1", `{"location":"Shanghai"}`, "get_weather", "nope", 2, "closure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reqs := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqs++
				if reqs == 1 {
					writeSSE(w,
						`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"`+tc.callID+`","name":"`+tc.callName+`","input":{}}}`,
						`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":`+jsonString(tc.args)+`}}`,
						`{"type":"content_block_stop","index":0}`,
						`{"type":"message_stop"}`,
					)
					return
				}
				writeSSE(w,
					`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"`+tc.closure+`"}}`,
					`{"type":"content_block_stop","index":0}`,
					`{"type":"message_stop"}`,
				)
			}))
			defer server.Close()
			client := New(server.URL, "test-key", nil, true)
			res := (&ToolUseCase{client: client}).Run(context.Background(), "m")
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
	if f.Name != "messages" {
		t.Errorf("Name = %q, want messages", f.Name)
	}
	cases := f.Cases(registry.Params{
		Config: &config.Config{BaseURL: "http://mock", APIKey: "k"},
		Stream: true,
	})
	want := []string{"messages:basic", "messages:system", "messages:multiturn", "messages:thinking", "messages:cache_control", "messages:tool-use",
		"messages:multi-tool", "messages:thinking-tool-use", "messages:stream-usage", "messages:truncation",
		"messages:probe-temperature-0", "messages:probe-temperature-1", "messages:probe-temperature-below",
		"messages:probe-temperature-1-1", "messages:probe-temperature-2", "messages:probe-temperature-above",
		"messages:probe-top_p-0", "messages:probe-top_p-1", "messages:probe-top_p-above", "messages:probe-top_p-0.5",
		"messages:probe-stop-16", "messages:probe-stop-17", "messages:probe-stop-1",
		"messages:probe-max-tokens-0",
		"messages:probe-thinking-disabled", "messages:probe-thinking-enabled", "messages:probe-thinking-default", "messages:probe-thinking-budget-ignored", "messages:probe-thinking-budget",
		"messages:probe-output-config-effort-low", "messages:probe-output-config-effort-high", "messages:probe-output-config-effort-max",
		"messages:probe-output-config-effort-minimal", "messages:probe-output-config-effort-medium",
		"messages:probe-output-config-effort-xhigh", "messages:probe-output-config-effort-ultra",
		"messages:probe-output-config-effort-invalid",
		"messages:probe-tool-choice-none", "messages:probe-tool-choice-any", "messages:probe-tool-choice-named",
		"messages:probe-tool-disable-parallel", "messages:probe-tool-cache-control", "messages:probe-tool-thinking-any",
		"messages:probe-reasoning-history-tools", "messages:probe-reasoning-history-tools-missing",
		"messages:probe-reasoning-history-no-tools", "messages:probe-tool-history-continuation",
		"messages:probe-compat-container", "messages:probe-compat-mcp-servers", "messages:probe-compat-service-tier",
		"messages:probe-compat-top-k", "messages:probe-compat-metadata-user-id",
		"messages:probe-compat-metadata-user-id-invalid", "messages:probe-compat-metadata-other",
		"messages:probe-max-tokens-below", "messages:probe-stream-invalid",
		"messages:probe-image-png", "messages:probe-image-jpeg", "messages:probe-image-gif", "messages:probe-image-webp",
		"messages:probe-image-mime-mismatch", "messages:probe-two-images", "messages:probe-image-corrupt",
		"messages:probe-image-role-system", "messages:probe-image-role-assistant",
		"messages:auth-invalid", "messages:auth-missing", "messages:missing-model", "messages:missing-required", "messages:invalid-param",
		"messages:missing-tool-output", "messages:orphan-tool-output"}
	if len(cases) != len(want) {
		t.Fatalf("got %d cases, want %d", len(cases), len(want))
	}
	for i, id := range want {
		if cases[i].ID() != id {
			t.Errorf("cases[%d].ID() = %q, want %q", i, cases[i].ID(), id)
		}
	}
	if bc := f.Benchmark(registry.Params{Config: &config.Config{BaseURL: "http://mock", APIKey: "k"}}); bc.ID() != "messages:benchmark" {
		t.Errorf("benchmark ID = %q, want messages:benchmark", bc.ID())
	}
}

// --- benchmark metrics ---

func TestBenchmarkCapsMaxTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxTokens != 4096 {
			t.Errorf("request max_tokens = %d, want 4096", req.MaxTokens)
		}
		msgStream(w, "a", "b")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	bc := &BenchmarkCase{client: client}
	if m := bc.Run(context.Background(), "m", "long prompt"); m.Err != nil {
		t.Fatalf("unexpected error: %v", m.Err)
	}
}

// TestBenchmarkMaxTokensFromParams covers --max-output-tokens for messages:
// the cap travels through Params into the benchmark request.
func TestBenchmarkMaxTokensFromParams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		if req.MaxTokens != 64 {
			t.Errorf("request max_tokens = %d, want 64", req.MaxTokens)
		}
		msgStream(w, "a")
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

func TestBenchmarkMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		msgStream(w, "a", "b", "c")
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
		body := "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n"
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

func TestBenchmarkReasoningEffortNoneDisablesThinking(t *testing.T) {
	for _, tc := range []struct {
		effort   string
		wantType string
	}{
		{"none", "disabled"},
		{"high", ""},
	} {
		t.Run(tc.effort, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req := decodeRequest(t, r)
				if tc.wantType == "" {
					if req.Thinking != nil {
						t.Errorf("thinking = %+v, want nil for effort %q", req.Thinking, tc.effort)
					}
				} else if req.Thinking == nil || req.Thinking.Type != tc.wantType {
					t.Errorf("thinking = %+v, want type %q", req.Thinking, tc.wantType)
				}
				msgStream(w, "pong")
			}))
			defer server.Close()

			bc := Format().Benchmark(registry.Params{
				Config:          &config.Config{BaseURL: server.URL, APIKey: "k"},
				Stream:          true,
				ReasoningEffort: tc.effort,
			})
			if m := bc.Run(context.Background(), "m", "p"); m.Err != nil {
				t.Fatalf("unexpected error: %v", m.Err)
			}
		})
	}
}

func TestHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"unsupported field"}}`)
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

// TestSystemRetriesWithoutTemperature covers models that reject the
// temperature parameter: the case sends temperature 0 to make its exact-match
// assertion deterministic, and must retry once without it rather than
// reporting the system prompt as unsupported.
func TestSystemRetriesWithoutTemperature(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"type":"unsupported_value","message":"Unsupported value: 'temperature' does not support 0 with this model."}}`)
			return
		}
		if req.Temperature != nil {
			t.Errorf("retry temperature = %v, want nil", *req.Temperature)
		}
		msgStream(w, "hello")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&SystemCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass after retry, got: %s", res.Detail)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

// --- exchange evidence, block replay and auth modes ---

func TestStreamToolUseFragments(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu1","name":"get_weather","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"location\":\"Shanghai\"}"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{
		Model: "m", MaxTokens: 64, Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("ToolCalls = %d, want 1", len(res.ToolCalls))
	}
	tc := res.ToolCalls[0]
	if tc.ID != "tu1" || tc.Name != "get_weather" {
		t.Errorf("tool call = %+v, want tu1/get_weather", tc)
	}
	if !strings.Contains(string(tc.Input), `"location":"Shanghai"`) {
		t.Errorf("Input = %s, want location Shanghai", tc.Input)
	}
	if len(res.Blocks) != 1 {
		t.Fatalf("Blocks = %d, want 1", len(res.Blocks))
	}
	block := string(res.Blocks[0])
	for _, want := range []string{`"type":"tool_use"`, `"id":"tu1"`, `"location":"Shanghai"`} {
		if !strings.Contains(block, want) {
			t.Errorf("block %s missing %s", block, want)
		}
	}
}

func TestStreamThinkingPreserved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig1"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu1","name":"get_weather","input":{}}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"location\":\"Shanghai\"}"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{
		Model: "m", MaxTokens: 64, Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Blocks) < 2 {
		t.Fatalf("Blocks = %d, want at least 2", len(res.Blocks))
	}
	thinking := string(res.Blocks[0])
	if !strings.Contains(thinking, `"type":"thinking"`) || !strings.Contains(thinking, `"signature":"sig1"`) || !strings.Contains(thinking, `"thinking":"hm"`) {
		t.Errorf("first block = %s, want thinking with signature", thinking)
	}
	if !strings.Contains(string(res.Blocks[1]), `"type":"tool_use"`) {
		t.Errorf("second block = %s, want tool_use after thinking", res.Blocks[1])
	}
}

func TestStreamUsageMerge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":4}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res, err := client.Send(context.Background(), &Request{
		Model: "m", MaxTokens: 64, Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Usage == nil {
		t.Fatal("Usage = nil")
	}
	if res.Usage.InputTokens != 10 || res.Usage.OutputTokens != 5 || res.Usage.CacheReadInputTokens != 4 {
		t.Errorf("Usage = %+v, want input 10 output 5 cache_read 4", res.Usage)
	}
	raw := string(res.Exchange.Usage)
	if !strings.Contains(raw, `"input_tokens":10`) || !strings.Contains(raw, `"output_tokens":5`) {
		t.Errorf("Exchange.Usage = %s, want merged raw usage", raw)
	}
	if len(res.Exchange.UsageIssues) != 0 {
		t.Errorf("UsageIssues = %v, want none", res.Exchange.UsageIssues)
	}
}

func TestExchangeTerminalAndUsagePlain(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantIssues int
	}{
		{"consistent", `{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`, 0},
		{"missing output", `{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10}}`, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tc.body)
			}))
			defer server.Close()

			client := New(server.URL, "test-key", nil, false)
			res, err := client.Send(context.Background(), &Request{
				Model: "m", MaxTokens: 16, Messages: []Message{{Role: "user", Content: "hi"}},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			ex := res.Exchange
			if ex.Finish != "end_turn" || ex.Terminal != "end_turn" {
				t.Errorf("Finish/Terminal = %q/%q, want end_turn/end_turn", ex.Finish, ex.Terminal)
			}
			if len(ex.UsageIssues) != tc.wantIssues {
				t.Fatalf("UsageIssues = %v, want %d issues", ex.UsageIssues, tc.wantIssues)
			}
			if tc.wantIssues == 1 && !strings.Contains(ex.UsageIssues[0], "output_tokens") {
				t.Errorf("issue = %q, want mention of output_tokens", ex.UsageIssues[0])
			}
		})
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
	var gotKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"bad key"}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	body := []byte(`{"model":"m","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
	res, err := client.SendRaw(context.Background(), body, registry.AuthMissing)
	if err == nil || res == nil {
		t.Fatalf("expected res+err for HTTP 401, got %v/%v", res, err)
	}
	if gotKey != "" {
		t.Errorf("x-api-key = %q, want absent", gotKey)
	}
	if res.Exchange.HTTPStatus != 401 || !strings.Contains(string(res.Exchange.Error), "authentication_error") {
		t.Errorf("Exchange = %+v, want 401 with parsed error", res.Exchange)
	}
	_, _ = client.SendRaw(context.Background(), body, registry.AuthInvalid)
	if gotKey != "invalid-test-credential" {
		t.Errorf("x-api-key = %q, want invalid credential", gotKey)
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
		body := "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n"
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

func TestStreamErrorEvent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&BasicCase{client: client}).Run(context.Background(), "m")
	if res.Verdict != registry.VerdictFail {
		t.Fatalf("Verdict = %q, want FAIL", res.Verdict)
	}
	if !strings.Contains(res.Detail, "Overloaded") {
		t.Errorf("Detail = %q, want upstream message", res.Detail)
	}
	if len(res.Exchanges) != 1 || !strings.Contains(string(res.Exchanges[0].Error), "overloaded_error") {
		t.Errorf("Exchanges = %+v, want error object with overloaded_error", res.Exchanges)
	}
}

// --- negative and error-contract cases ---

func runMessagesNegative(t *testing.T, id string, handler http.HandlerFunc) *registry.CompatResult {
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

func TestMessagesNegativeCasesRejected(t *testing.T) {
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
		{"messages:auth-invalid", 401, func(t *testing.T, r *http.Request, _ map[string]any) {
			if got := r.Header.Get("x-api-key"); got != "invalid-test-credential" {
				t.Errorf("x-api-key = %q, want invalid credential", got)
			}
		}},
		{"messages:auth-missing", 401, func(t *testing.T, r *http.Request, _ map[string]any) {
			if got := r.Header.Get("x-api-key"); got != "" {
				t.Errorf("x-api-key = %q, want absent", got)
			}
		}},
		{"messages:missing-model", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if _, ok := body["model"]; ok {
				t.Error("body has model, want it omitted")
			}
		}},
		{"messages:missing-required", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if _, ok := body["messages"]; ok {
				t.Error("body has messages, want it omitted")
			}
		}},
		{"messages:invalid-param", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			if body["max_tokens"] != float64(-1) {
				t.Errorf("max_tokens = %v, want -1", body["max_tokens"])
			}
		}},
		{"messages:missing-tool-output", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			msgs, _ := body["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("messages = %v, want 3 entries", body["messages"])
			}
			assistant, _ := msgs[1].(map[string]any)
			blocks, _ := assistant["content"].([]any)
			if len(blocks) != 1 {
				t.Fatalf("assistant content = %v, want one tool_use block", assistant["content"])
			}
			block, _ := blocks[0].(map[string]any)
			if block["type"] != "tool_use" || block["id"] != "toolu_missing" {
				t.Errorf("assistant block = %v, want tool_use toolu_missing", block)
			}
		}},
		{"messages:orphan-tool-output", 400, func(t *testing.T, _ *http.Request, body map[string]any) {
			msgs, _ := body["messages"].([]any)
			if len(msgs) != 1 {
				t.Fatalf("messages = %v, want 1 entry", body["messages"])
			}
			first, _ := msgs[0].(map[string]any)
			blocks, _ := first["content"].([]any)
			if len(blocks) != 1 {
				t.Fatalf("user content = %v, want one tool_result block", first["content"])
			}
			block, _ := blocks[0].(map[string]any)
			if block["type"] != "tool_result" || block["tool_use_id"] != "toolu_orphan" {
				t.Errorf("user block = %v, want tool_result toolu_orphan", block)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			res := runMessagesNegative(t, tc.id, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode body: %v", err)
				}
				if tc.check != nil {
					tc.check(t, r, body)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"bad"}}`)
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

func TestMessagesNegativeCaseFailures(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		res := runMessagesNegative(t, "messages:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{}`)
		})
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "expected rejection") {
			t.Errorf("res = %+v, want FAIL expected rejection", res)
		}
	})
	t.Run("server error", func(t *testing.T) {
		res := runMessagesNegative(t, "messages:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"type":"error","error":{"type":"api_error"}}`)
		})
		if res.Verdict != registry.VerdictFail {
			t.Errorf("Verdict = %q, want FAIL", res.Verdict)
		}
	})
	t.Run("no error object", func(t *testing.T) {
		res := runMessagesNegative(t, "messages:auth-invalid", func(w http.ResponseWriter, r *http.Request) {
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
			if c.ID() == "messages:auth-invalid" {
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
