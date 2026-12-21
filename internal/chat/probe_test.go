package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

var validProbeToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

var chatProbeReasoningEfforts = map[string]bool{
	"none": true, "low": true, "high": true, "max": true,
	"minimal": true, "medium": true, "xhigh": true, "ultra": true,
}

// chatProbeToolChoiceNone reports whether the raw tool_choice asks for no
// tool call.
func chatProbeToolChoiceNone(body map[string]any) bool {
	switch v := body["tool_choice"].(type) {
	case string:
		return v == "none"
	case map[string]any:
		t, _ := v["type"].(string)
		return t == "none"
	}
	return false
}

// probeDataURLValid reports whether u is a base64 data URL with valid payload.
func probeDataURLValid(u string) bool {
	_, payload, ok := strings.Cut(u, ";base64,")
	if !ok {
		return false
	}
	_, err := base64.StdEncoding.DecodeString(payload)
	return err == nil
}

// chatProbeVision inspects image blocks in a chat request and returns the
// image count or a rejection param.
func chatProbeVision(body map[string]any) (int, string) {
	images := 0
	msgs, _ := body["messages"].([]any)
	for _, rawMsg := range msgs {
		mm, _ := rawMsg.(map[string]any)
		role, _ := mm["role"].(string)
		blocks, _ := mm["content"].([]any)
		for _, rawBlock := range blocks {
			bm, _ := rawBlock.(map[string]any)
			switch bm["type"] {
			case "image_url":
				img, _ := bm["image_url"].(map[string]any)
				u, _ := img["url"].(string)
				if !probeDataURLValid(u) {
					return images, "image_url"
				}
				if d, _ := img["detail"].(string); d != "" {
					switch d {
					case "low", "high", "original", "auto":
					default:
						return images, "detail"
					}
				}
				if role == "system" || role == "assistant" {
					return images, "messages"
				}
				images++
			case "file":
				u, _ := bm["file_data"].(string)
				if !probeDataURLValid(u) {
					return images, "file_data"
				}
				if role == "system" || role == "assistant" {
					return images, "messages"
				}
				images++
			}
		}
	}
	return images, ""
}

// chatProbeHistoryMissingReasoning reports whether a thinking-on request with
// tools continues from a tool result but an assistant tool-call message omits
// reasoning_content.
func chatProbeHistoryMissingReasoning(body map[string]any) bool {
	if tools, ok := body["tools"].([]any); !ok || len(tools) == 0 {
		return false
	}
	explicitOn := false
	if th, ok := body["thinking"].(map[string]any); ok {
		if typ, _ := th["type"].(string); typ == "enabled" {
			explicitOn = true
		}
	}
	if s, ok := body["reasoning_effort"].(string); ok && s != "" && s != "none" {
		explicitOn = true
	}
	if !explicitOn {
		return false
	}
	msgs, _ := body["messages"].([]any)
	if len(msgs) == 0 {
		return false
	}
	last, _ := msgs[len(msgs)-1].(map[string]any)
	if last["role"] != "tool" {
		return false
	}
	for _, raw := range msgs {
		m, _ := raw.(map[string]any)
		if m["role"] != "assistant" {
			continue
		}
		tcs, _ := m["tool_calls"].([]any)
		if len(tcs) == 0 {
			continue
		}
		if rc, _ := m["reasoning_content"].(string); rc == "" {
			return true
		}
	}
	return false
}

// newChatProbeServer applies chat probe acceptance rules: sampling ranges,
// capability parameter validation, reasoning_content and tool_calls responses.
func newChatProbeServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		reject := func(param string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"type":"invalid_request_error","param":"`+param+`"}}`)
		}
		if v, ok := body["stream"]; ok {
			if _, isBool := v.(bool); !isBool {
				reject("stream")
				return
			}
		}
		if _, ok := body["stream_options"]; ok {
			if b, ok := body["stream"].(bool); !ok || !b {
				reject("stream_options")
				return
			}
		}
		if v, ok := body["temperature"].(float64); ok && (v < 0 || v > 2) {
			reject("temperature")
			return
		}
		if v, ok := body["top_p"].(float64); ok && (v < 0 || v > 1) {
			reject("top_p")
			return
		}
		if s, ok := body["stop"].([]any); ok && len(s) > 16 {
			reject("stop")
			return
		}
		if v, ok := body["top_logprobs"].(float64); ok && (v < 0 || v > 20) {
			reject("top_logprobs")
			return
		}
		for _, key := range []string{"max_completion_tokens", "max_tokens"} {
			if v, ok := body[key].(float64); ok && v <= 0 {
				reject(key)
				return
			}
		}
		if v, ok := body["max_tokens"].(float64); ok && v > 393216 {
			reject("max_tokens")
			return
		}
		if s, ok := body["reasoning_effort"].(string); ok && !chatProbeReasoningEfforts[s] {
			reject("reasoning_effort")
			return
		}
		if th, ok := body["thinking"].(map[string]any); ok {
			typ, _ := th["type"].(string)
			if typ != "enabled" && typ != "disabled" {
				reject("thinking")
				return
			}
		}
		if tools, ok := body["tools"].([]any); ok {
			seen := map[string]bool{}
			for _, raw := range tools {
				tm, _ := raw.(map[string]any)
				fn, _ := tm["function"].(map[string]any)
				name, _ := fn["name"].(string)
				if name == "" || len(name) > 128 || !validProbeToolName.MatchString(name) || seen[name] {
					reject("tools")
					return
				}
				seen[name] = true
			}
		}
		if chatProbeHistoryMissingReasoning(body) {
			reject("reasoning_content")
			return
		}
		if rf, ok := body["response_format"].(map[string]any); ok {
			typ, _ := rf["type"].(string)
			if typ != "text" && typ != "json_object" {
				reject("response_format")
				return
			}
		}
		if s, ok := body["user_id"].(string); ok && (len(s) > 512 || !validProbeToolName.MatchString(s)) {
			reject("user_id")
			return
		}
		images, imageReject := chatProbeVision(body)
		if imageReject != "" {
			reject(imageReject)
			return
		}
		if images > 0 {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"{\"red_squares\": %d}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, cases.VisionRedSquares*images)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if lp, ok := body["logprobs"].(bool); ok && lp {
			io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"logprobs":{"content":[{"token":"pong"}]},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
			return
		}
		reasoningOn := true
		if s, ok := body["reasoning_effort"].(string); ok && s == "none" {
			reasoningOn = false
		}
		if th, ok := body["thinking"].(map[string]any); ok {
			if typ, _ := th["type"].(string); typ == "disabled" {
				reasoningOn = false
			}
		}
		message := map[string]any{"content": "pong"}
		if msgs, ok := body["messages"].([]any); ok && len(msgs) > 0 {
			if first, ok := msgs[0].(map[string]any); ok && first["content"] == cases.JSONEscapePrompt {
				message["content"] = cases.JSONEscapeExpected
			}
		}
		if reasoningOn {
			message["reasoning_content"] = "thinking"
		}
		finish := "stop"
		if msgs, ok := body["messages"].([]any); ok && len(msgs) > 0 {
			if first, ok := msgs[0].(map[string]any); ok && first["content"] == cases.TruncationPrompt {
				finish = "length"
			}
		}
		if tools, ok := body["tools"].([]any); ok && len(tools) > 0 && !chatProbeToolChoiceNone(body) {
			tm, _ := tools[0].(map[string]any)
			fn, _ := tm["function"].(map[string]any)
			name, _ := fn["name"].(string)
			args := `{"code":"probe","count":1,"ok":true}`
			if name == "get_weather" {
				args = `{"location":"Shanghai"}`
			}
			message["tool_calls"] = []any{map[string]any{
				"id": "c1", "type": "function",
				"function": map[string]any{"name": name, "arguments": args},
			}}
			finish = "tool_calls"
		}
		out, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": message, "finish_reason": finish}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
		w.Write(out)
	}))
}

func chatProbeProfile() *profile.Profile {
	rejected := map[string]bool{
		"chat:probe-temperature-below":               true,
		"chat:probe-temperature-above":               true,
		"chat:probe-top_p-above":                     true,
		"chat:probe-stop-17":                         true,
		"chat:probe-logprobs-21":                     true,
		"chat:probe-max-completion-tokens-0":         true,
		"chat:probe-stream-options-without-stream":   true,
		"chat:probe-stream-invalid":                  true,
		"chat:probe-reasoning-effort-invalid":        true,
		"chat:probe-reasoning-history-tools-missing": true,
		"chat:probe-tool-name-129":                   true,
		"chat:probe-tool-name-invalid":               true,
		"chat:probe-tool-name-duplicate":             true,
		"chat:probe-response-format-json-schema":     true,
		"chat:probe-response-format-invalid":         true,
		"chat:probe-max-tokens-field-0":              true,
		"chat:probe-max-tokens-field-below":          true,
		"chat:probe-max-tokens-over":                 true,
		"chat:probe-user-id-513":                     true,
		"chat:probe-user-id-invalid":                 true,
		"chat:probe-image-detail-invalid":            true,
		"chat:probe-image-corrupt":                   true,
		"chat:probe-image-role-system":               true,
		"chat:probe-image-role-assistant":            true,
	}
	facts := map[string]map[string]string{
		"chat:probe-logprobs-0":               {"logprobs_present": "true"},
		"chat:probe-logprobs-20":              {"logprobs_present": "true"},
		"chat:probe-reasoning-effort-none":    {"reasoning_present": "false"},
		"chat:probe-reasoning-effort-low":     {"reasoning_present": "true"},
		"chat:probe-reasoning-effort-high":    {"reasoning_present": "true"},
		"chat:probe-reasoning-effort-max":     {"reasoning_present": "true"},
		"chat:probe-reasoning-effort-minimal": {"reasoning_present": "true"},
		"chat:probe-reasoning-effort-medium":  {"reasoning_present": "true"},
		"chat:probe-reasoning-effort-xhigh":   {"reasoning_present": "true"},
		"chat:probe-reasoning-effort-ultra":   {"reasoning_present": "true"},
		"chat:probe-thinking-disabled":        {"reasoning_present": "false"},
		"chat:probe-thinking-enabled":         {"reasoning_present": "true"},
		"chat:probe-thinking-default":         {"reasoning_present": "true"},
		"chat:probe-thinking-budget":          {"reasoning_present": "true", "budget_exhausted": "true"},
		"chat:probe-tool-choice-none":         {"tool_call_present": "false"},
		"chat:probe-tool-choice-required":     {"tool_call_present": "true"},
		"chat:probe-tool-choice-named":        {"tool_call_present": "true"},
		"chat:probe-multi-tool":               {"tool_call_present": "true"},
		"chat:probe-tool-thinking":            {"tool_call_present": "true"},
		"chat:probe-tool-strict":              {"tool_args_schema_ok": "true"},
		"chat:probe-image-png":                {"image_answer_ok": "true"},
		"chat:probe-image-jpeg":               {"image_answer_ok": "true"},
		"chat:probe-image-gif":                {"image_answer_ok": "true"},
		"chat:probe-image-webp":               {"image_answer_ok": "true"},
		"chat:probe-image-detail-low":         {"image_answer_ok": "true"},
		"chat:probe-image-detail-high":        {"image_answer_ok": "true"},
		"chat:probe-image-detail-auto":        {"image_answer_ok": "true"},
		"chat:probe-image-mime-mismatch":      {"image_answer_ok": "true"},
		"chat:probe-image-file-data":          {"image_answer_ok": "true"},
		"chat:probe-two-images":               {"image_answer_ok": "true"},
		"chat:probe-json-escape":              {"json_escape_ok": "true"},
	}
	probes := map[string]profile.ProbeObservation{}
	for _, c := range probeCases(New("http://unused", "k", nil, false), nil) {
		obs := profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}
		if rejected[c.ID()] {
			obs.Outcome = profile.OutcomeRejected
			obs.HTTPStatus = 400
		}
		if f, ok := facts[c.ID()]; ok {
			obs.Facts = f
		}
		probes[c.ID()] = obs
	}
	return &profile.Profile{Version: profile.Version, Probes: probes}
}

func TestChatProbesMatchProfile(t *testing.T) {
	server := newChatProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	probes := probeCases(client, chatProbeProfile())
	if len(probes) != 72 {
		t.Fatalf("probes = %d, want 72", len(probes))
	}
	for _, c := range probes {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictPass {
			t.Errorf("%s verdict = %q, want PASS (detail %s)", c.ID(), res.Verdict, res.Detail)
		}
	}
}

func TestChatProbeRequestShapes(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		byID[c.ID()] = c
	}
	if _, ok := byID["chat:probe-max-tokens-0"]; ok {
		t.Errorf("retired probe chat:probe-max-tokens-0 still present")
	}
	checks := map[string]func(t *testing.T, body map[string]any){
		"chat:probe-temperature-0":     func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", 0) },
		"chat:probe-temperature-2":     func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", 2) },
		"chat:probe-temperature-below": func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", -0.1) },
		"chat:probe-temperature-above": func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", 2.1) },
		"chat:probe-top_p-0":           func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_p", 0) },
		"chat:probe-top_p-1":           func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_p", 1) },
		"chat:probe-top_p-above":       func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_p", 1.1) },
		"chat:probe-top_p-0.5":         func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_p", 0.5) },
		"chat:probe-stop-16": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop"].([]any); !ok || len(s) != 16 {
				t.Errorf("stop = %#v, want 16 items", b["stop"])
			}
		},
		"chat:probe-stop-17": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop"].([]any); !ok || len(s) != 17 {
				t.Errorf("stop = %#v, want 17 items", b["stop"])
			}
		},
		"chat:probe-stop-string": func(t *testing.T, b map[string]any) {
			if b["stop"] != "STOP" {
				t.Errorf("stop = %#v, want STOP", b["stop"])
			}
		},
		"chat:probe-stream-options-without-stream": func(t *testing.T, b map[string]any) {
			if _, ok := b["stream"]; ok {
				t.Errorf("stream present: %v", b["stream"])
			}
			so, _ := b["stream_options"].(map[string]any)
			if so["include_usage"] != true {
				t.Errorf("stream_options = %#v, want include_usage true", b["stream_options"])
			}
		},
		"chat:probe-stream-invalid": func(t *testing.T, b map[string]any) {
			if b["stream"] != "invalid" {
				t.Errorf("stream = %#v, want invalid", b["stream"])
			}
		},
		"chat:probe-logprobs-0": func(t *testing.T, b map[string]any) {
			if b["logprobs"] != true {
				t.Errorf("logprobs = %v, want true", b["logprobs"])
			}
			assertFloat(t, b, "top_logprobs", 0)
		},
		"chat:probe-logprobs-20":             func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_logprobs", 20) },
		"chat:probe-logprobs-21":             func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_logprobs", 21) },
		"chat:probe-max-completion-tokens-0": func(t *testing.T, b map[string]any) { assertFloat(t, b, "max_completion_tokens", 0) },
		"chat:probe-reasoning-effort-low": func(t *testing.T, b map[string]any) {
			if b["reasoning_effort"] != "low" {
				t.Errorf("reasoning_effort = %v, want low", b["reasoning_effort"])
			}
		},
		"chat:probe-thinking-enabled": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want type enabled", b["thinking"])
			}
		},
		"chat:probe-tool-choice-named": func(t *testing.T, b map[string]any) {
			tc, _ := b["tool_choice"].(map[string]any)
			fn, _ := tc["function"].(map[string]any)
			if tc["type"] != "function" || fn["name"] != "record" {
				t.Errorf("tool_choice = %#v, want function record", b["tool_choice"])
			}
		},
		"chat:probe-tool-strict": func(t *testing.T, b map[string]any) {
			tools, _ := b["tools"].([]any)
			if len(tools) != 1 {
				t.Fatalf("tools = %#v, want 1", b["tools"])
			}
			tool, _ := tools[0].(map[string]any)
			fn, _ := tool["function"].(map[string]any)
			if fn["strict"] != true {
				t.Errorf("tool strict = %#v, want true", fn["strict"])
			}
			if b["tool_choice"] != "required" {
				t.Errorf("tool_choice = %#v, want required", b["tool_choice"])
			}
		},
		"chat:probe-response-format-json-schema": func(t *testing.T, b map[string]any) {
			rf, _ := b["response_format"].(map[string]any)
			js, _ := rf["json_schema"].(map[string]any)
			if js["name"] != "probe" {
				t.Errorf("response_format = %#v, want json_schema name probe", b["response_format"])
			}
		},
		"chat:probe-json-escape": func(t *testing.T, b map[string]any) {
			rf, _ := b["response_format"].(map[string]any)
			if rf["type"] != "json_object" {
				t.Errorf("response_format = %#v, want json_object", b["response_format"])
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 1 {
				t.Fatalf("messages = %#v, want 1", b["messages"])
			}
			msg, _ := msgs[0].(map[string]any)
			if msg["content"] != cases.JSONEscapePrompt {
				t.Errorf("prompt = %v, want JSON escape prompt", msg["content"])
			}
		},
		"chat:probe-tool-history-continuation": func(t *testing.T, b map[string]any) {
			if b["reasoning_effort"] != "none" {
				t.Errorf("reasoning_effort = %v, want none", b["reasoning_effort"])
			}
			if tools, _ := b["tools"].([]any); len(tools) != 1 {
				t.Errorf("tools = %#v, want 1", b["tools"])
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 5 {
				t.Fatalf("messages = %d, want 5", len(msgs))
			}
			roles := []string{"user", "assistant", "tool", "assistant", "user"}
			for i, want := range roles {
				msg, _ := msgs[i].(map[string]any)
				if msg["role"] != want {
					t.Errorf("messages[%d].role = %v, want %s", i, msg["role"], want)
				}
			}
			assistant, _ := msgs[1].(map[string]any)
			calls, _ := assistant["tool_calls"].([]any)
			if len(calls) != 1 {
				t.Fatalf("assistant tool_calls = %#v, want 1", assistant["tool_calls"])
			}
			call, _ := calls[0].(map[string]any)
			if call["id"] != "call_hist_1" {
				t.Errorf("tool call id = %v, want call_hist_1", call["id"])
			}
			toolMsg, _ := msgs[2].(map[string]any)
			if toolMsg["tool_call_id"] != "call_hist_1" {
				t.Errorf("tool message id = %v, want call_hist_1", toolMsg["tool_call_id"])
			}
		},
		"chat:probe-max-tokens-field-0":     func(t *testing.T, b map[string]any) { assertFloat(t, b, "max_tokens", 0) },
		"chat:probe-max-tokens-field-below": func(t *testing.T, b map[string]any) { assertFloat(t, b, "max_tokens", -1) },
		"chat:probe-max-tokens-upper":       func(t *testing.T, b map[string]any) { assertFloat(t, b, "max_tokens", 393216) },
		"chat:probe-max-tokens-over":        func(t *testing.T, b map[string]any) { assertFloat(t, b, "max_tokens", 393217) },
		"chat:probe-reasoning-effort-medium": func(t *testing.T, b map[string]any) {
			if b["reasoning_effort"] != "medium" {
				t.Errorf("reasoning_effort = %v, want medium", b["reasoning_effort"])
			}
		},
		"chat:probe-reasoning-effort-xhigh": func(t *testing.T, b map[string]any) {
			if b["reasoning_effort"] != "xhigh" {
				t.Errorf("reasoning_effort = %v, want xhigh", b["reasoning_effort"])
			}
		},
		"chat:probe-reasoning-effort-ultra": func(t *testing.T, b map[string]any) {
			if b["reasoning_effort"] != "ultra" {
				t.Errorf("reasoning_effort = %v, want ultra", b["reasoning_effort"])
			}
		},
		"chat:probe-thinking-default": func(t *testing.T, b map[string]any) {
			if _, ok := b["thinking"]; ok {
				t.Errorf("thinking present: %#v", b["thinking"])
			}
			if _, ok := b["reasoning_effort"]; ok {
				t.Errorf("reasoning_effort present: %v", b["reasoning_effort"])
			}
		},
		"chat:probe-thinking-budget": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want enabled", b["thinking"])
			}
			if b["max_tokens"] != float64(cases.TruncationMaxTokens) {
				t.Errorf("max_tokens = %v, want %d", b["max_tokens"], cases.TruncationMaxTokens)
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 1 {
				t.Fatalf("messages = %#v, want 1", b["messages"])
			}
			msg, _ := msgs[0].(map[string]any)
			if msg["content"] != cases.TruncationPrompt {
				t.Errorf("prompt = %v, want truncation prompt", msg["content"])
			}
		},
		"chat:probe-reasoning-history-tools": func(t *testing.T, b map[string]any) {
			assertChatHistoryTools(t, b, true)
		},
		"chat:probe-reasoning-history-tools-missing": func(t *testing.T, b map[string]any) {
			assertChatHistoryTools(t, b, false)
		},
		"chat:probe-reasoning-history-no-tools": func(t *testing.T, b map[string]any) {
			if _, ok := b["tools"]; ok {
				t.Errorf("tools present in no-tools probe")
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("messages = %d, want 3", len(msgs))
			}
			asst, _ := msgs[1].(map[string]any)
			if asst["role"] != "assistant" || asst["reasoning_content"] != "I will reply OK." {
				t.Errorf("assistant = %#v, want assistant with reasoning_content", asst)
			}
		},
		"chat:probe-user-id-512": func(t *testing.T, b map[string]any) {
			if s, _ := b["user_id"].(string); len(s) != 512 {
				t.Errorf("user_id len = %d, want 512", len(s))
			}
		},
		"chat:probe-user-id-invalid": func(t *testing.T, b map[string]any) {
			if b["user_id"] != "bad user@id" {
				t.Errorf("user_id = %v, want bad user@id", b["user_id"])
			}
		},
		"chat:probe-frequency-penalty": func(t *testing.T, b map[string]any) { assertFloat(t, b, "frequency_penalty", 0.5) },
		"chat:probe-image-png": func(t *testing.T, b map[string]any) {
			role, blocks := chatMessageBlocks(t, b, 0)
			if role != "user" {
				t.Errorf("role = %q, want user", role)
			}
			img := chatImageURLFor(t, blocks)
			if u, _ := img["url"].(string); !strings.HasPrefix(u, "data:image/png;base64,") {
				t.Errorf("image url prefix = %q", u[:min(len(u), 30)])
			}
			if img["detail"] != "original" {
				t.Errorf("detail = %v, want original", img["detail"])
			}
			if tb := chatBlockByType(blocks, "text"); tb == nil || tb["text"] != cases.VisionSinglePrompt {
				t.Errorf("text block = %#v, want VisionSinglePrompt", tb)
			}
		},
		"chat:probe-image-webp": func(t *testing.T, b map[string]any) {
			_, blocks := chatMessageBlocks(t, b, 0)
			img := chatImageURLFor(t, blocks)
			if u, _ := img["url"].(string); !strings.HasPrefix(u, "data:image/webp;base64,") {
				t.Errorf("image url prefix = %q", u[:min(len(u), 30)])
			}
		},
		"chat:probe-image-detail-low": func(t *testing.T, b map[string]any) {
			_, blocks := chatMessageBlocks(t, b, 0)
			if img := chatImageURLFor(t, blocks); img["detail"] != "low" {
				t.Errorf("detail = %v, want low", img["detail"])
			}
		},
		"chat:probe-image-detail-invalid": func(t *testing.T, b map[string]any) {
			_, blocks := chatMessageBlocks(t, b, 0)
			if img := chatImageURLFor(t, blocks); img["detail"] != "invalid_detail" {
				t.Errorf("detail = %v, want invalid_detail", img["detail"])
			}
		},
		"chat:probe-image-mime-mismatch": func(t *testing.T, b map[string]any) {
			_, blocks := chatMessageBlocks(t, b, 0)
			img := chatImageURLFor(t, blocks)
			if u, _ := img["url"].(string); !strings.HasPrefix(u, "data:image/jpeg;base64,iVBOR") {
				t.Errorf("image url prefix = %q", u[:min(len(u), 30)])
			}
		},
		"chat:probe-image-file-data": func(t *testing.T, b map[string]any) {
			_, blocks := chatMessageBlocks(t, b, 0)
			fb := chatBlockByType(blocks, "file")
			if fb == nil {
				t.Fatalf("no file block in %#v", blocks)
			}
			if d, _ := fb["file_data"].(string); !strings.HasPrefix(d, "data:image/png;base64,") {
				t.Errorf("file_data prefix = %q", d[:min(len(d), 30)])
			}
			if fb["filename"] != "probe.png" {
				t.Errorf("filename = %v, want probe.png", fb["filename"])
			}
		},
		"chat:probe-two-images": func(t *testing.T, b map[string]any) {
			_, blocks := chatMessageBlocks(t, b, 0)
			count := 0
			for _, raw := range blocks {
				bm, _ := raw.(map[string]any)
				if bm["type"] == "image_url" {
					count++
				}
			}
			if count != 2 {
				t.Errorf("image blocks = %d, want 2", count)
			}
			if tb := chatBlockByType(blocks, "text"); tb == nil || tb["text"] != cases.VisionTwoPrompt {
				t.Errorf("text block = %#v, want VisionTwoPrompt", tb)
			}
		},
		"chat:probe-image-corrupt": func(t *testing.T, b map[string]any) {
			_, blocks := chatMessageBlocks(t, b, 0)
			img := chatImageURLFor(t, blocks)
			if u, _ := img["url"].(string); !strings.Contains(u, "not-valid-base64") {
				t.Errorf("corrupt url = %q", u)
			}
		},
		"chat:probe-image-role-system": func(t *testing.T, b map[string]any) {
			role, blocks := chatMessageBlocks(t, b, 0)
			if role != "system" || chatBlockByType(blocks, "image_url") == nil {
				t.Errorf("first message role=%q blocks=%#v, want system with image", role, blocks)
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 2 {
				t.Fatalf("messages len = %d, want 2", len(msgs))
			}
			second, _ := msgs[1].(map[string]any)
			if second["role"] != "user" || second["content"] != "Reply with OK." {
				t.Errorf("second message = %#v, want user Reply with OK.", second)
			}
		},
		"chat:probe-image-role-assistant": func(t *testing.T, b map[string]any) {
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 2 {
				t.Fatalf("messages len = %d, want 2", len(msgs))
			}
			first, _ := msgs[0].(map[string]any)
			if first["role"] != "user" || first["content"] != "Reply with OK." {
				t.Errorf("first message = %#v, want user Reply with OK.", first)
			}
			role, blocks := chatMessageBlocks(t, b, 1)
			if role != "assistant" || chatBlockByType(blocks, "image_url") == nil {
				t.Errorf("second message role=%q blocks=%#v, want assistant with image", role, blocks)
			}
		},
	}
	for id, check := range checks {
		c, ok := byID[id]
		if !ok {
			t.Fatalf("probe %s missing", id)
		}
		got = nil
		c.Run(context.Background(), "m")
		if got == nil {
			t.Fatalf("%s: no request captured", id)
		}
		check(t, got)
	}
}

func assertFloat(t *testing.T, body map[string]any, key string, want float64) {
	t.Helper()
	got, ok := body[key].(float64)
	if !ok || got != want {
		t.Errorf("%s = %v, want %v", key, body[key], want)
	}
}

func assertChatHistoryTools(t *testing.T, b map[string]any, withReasoning bool) {
	t.Helper()
	th, _ := b["thinking"].(map[string]any)
	if th["type"] != "enabled" {
		t.Errorf("thinking = %#v, want enabled", b["thinking"])
	}
	if b["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %v, want high", b["reasoning_effort"])
	}
	if tools, _ := b["tools"].([]any); len(tools) != 1 {
		t.Errorf("tools = %#v, want 1 tool", b["tools"])
	}
	msgs, _ := b["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %d, want 3", len(msgs))
	}
	last, _ := msgs[2].(map[string]any)
	if last["role"] != "tool" {
		t.Errorf("last role = %v, want tool", last["role"])
	}
	asst, _ := msgs[1].(map[string]any)
	if asst["role"] != "assistant" {
		t.Errorf("second role = %v, want assistant", asst["role"])
	}
	if tcs, _ := asst["tool_calls"].([]any); len(tcs) != 1 {
		t.Fatalf("tool_calls = %#v, want 1", asst["tool_calls"])
	}
	rc, _ := asst["reasoning_content"].(string)
	if withReasoning && rc == "" {
		t.Errorf("reasoning_content = %q, want non-empty", rc)
	}
	if !withReasoning {
		if _, ok := asst["reasoning_content"]; ok {
			t.Errorf("reasoning_content = %#v, want absent", asst["reasoning_content"])
		}
	}
}

func chatMessageBlocks(t *testing.T, body map[string]any, idx int) (string, []any) {
	t.Helper()
	msgs, _ := body["messages"].([]any)
	if len(msgs) <= idx {
		t.Fatalf("messages len = %d, want > %d", len(msgs), idx)
	}
	mm, _ := msgs[idx].(map[string]any)
	role, _ := mm["role"].(string)
	blocks, _ := mm["content"].([]any)
	return role, blocks
}

func chatBlockByType(blocks []any, typ string) map[string]any {
	for _, raw := range blocks {
		bm, _ := raw.(map[string]any)
		if bm["type"] == typ {
			return bm
		}
	}
	return nil
}

func chatImageURLFor(t *testing.T, blocks []any) map[string]any {
	t.Helper()
	b := chatBlockByType(blocks, "image_url")
	if b == nil {
		t.Fatalf("no image_url block in %#v", blocks)
	}
	img, _ := b["image_url"].(map[string]any)
	return img
}

func TestChatProbeObservationOnly(t *testing.T) {
	server := newChatProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		byID[c.ID()] = c
	}
	accepted := byID["chat:probe-temperature-2"].Run(context.Background(), "m")
	if accepted.Verdict != registry.VerdictInconclusive || !strings.Contains(accepted.Detail, "observed accepted") {
		t.Errorf("accepted observation = %+v, want INCONCLUSIVE observed accepted", accepted)
	}
	rejected := byID["chat:probe-temperature-above"].Run(context.Background(), "m")
	if rejected.Verdict != registry.VerdictInconclusive || !strings.Contains(rejected.Detail, "observed rejected") {
		t.Errorf("rejected observation = %+v, want INCONCLUSIVE observed rejected", rejected)
	}
}

func TestChatProbeFactMismatch(t *testing.T) {
	// Server accepts the request but never returns logprobs.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, chatProbeProfile()) {
		if c.ID() != "chat:probe-logprobs-20" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact logprobs_present") {
			t.Errorf("res = %+v, want FAIL fact logprobs_present", res)
		}
		return
	}
	t.Fatal("chat:probe-logprobs-20 not found")
}

func TestChatProbeReasoningFactMismatch(t *testing.T) {
	// Server accepts the request but never returns reasoning_content.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, chatProbeProfile()) {
		if c.ID() != "chat:probe-reasoning-effort-high" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact reasoning_present") {
			t.Errorf("res = %+v, want FAIL fact reasoning_present", res)
		}
		return
	}
	t.Fatal("chat:probe-reasoning-effort-high not found")
}

func TestChatProbeImageFactMismatch(t *testing.T) {
	// Server accepts the request but answers the wrong count.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"{\"red_squares\": 2}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, chatProbeProfile()) {
		if c.ID() != "chat:probe-image-png" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact image_answer_ok") {
			t.Errorf("res = %+v, want FAIL fact image_answer_ok", res)
		}
		return
	}
	t.Fatal("chat:probe-image-png not found")
}
