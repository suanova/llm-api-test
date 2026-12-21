package responses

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

var responsesProbeToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

var responsesProbeReasoningEfforts = map[string]bool{
	"none": true, "low": true, "high": true, "max": true,
	"minimal": true, "medium": true, "xhigh": true, "ultra": true,
}

// responsesToolChoiceNone reports whether the raw tool_choice asks for no tool
// call.
func responsesToolChoiceNone(body map[string]any) bool {
	switch v := body["tool_choice"].(type) {
	case string:
		return v == "none"
	case map[string]any:
		t, _ := v["type"].(string)
		return t == "none"
	}
	return false
}

// responsesReasoningOn reports whether the mock should emit a reasoning item:
// reasoning absent (provider default) or effort != none.
func responsesReasoningOn(body map[string]any) bool {
	r, ok := body["reasoning"].(map[string]any)
	if !ok {
		return true
	}
	effort, _ := r["effort"].(string)
	return effort != "none"
}

// responsesProbeMissingReasoningHistory reports whether a thinking-on tool
// request ends in a function_call_output but omits the reasoning item before
// the function_call.
func responsesProbeMissingReasoningHistory(body map[string]any) bool {
	rs, ok := body["reasoning"].(map[string]any)
	if !ok {
		return false
	}
	if effort, _ := rs["effort"].(string); effort == "none" {
		return false
	}
	tools, _ := body["tools"].([]any)
	if len(tools) == 0 {
		return false
	}
	items, ok := body["input"].([]any)
	if !ok {
		return false
	}
	hasCall, hasOutput, hasReasoning := false, false, false
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		switch item["type"] {
		case "reasoning":
			hasReasoning = true
		case "function_call":
			hasCall = true
		case "function_call_output":
			hasOutput = true
		}
	}
	return hasCall && hasOutput && !hasReasoning
}

func responsesProbeVision(body map[string]any) (int, string) {
	images := 0
	items, _ := body["input"].([]any)
	for _, rawItem := range items {
		item, _ := rawItem.(map[string]any)
		role, _ := item["role"].(string)
		blocks, _ := item["content"].([]any)
		for _, rawBlock := range blocks {
			block, _ := rawBlock.(map[string]any)
			if block["type"] != "input_image" {
				continue
			}
			u, hasURL := block["image_url"].(string)
			_, hasFile := block["file_id"].(string)
			if !hasURL && !hasFile {
				return images, "input"
			}
			if hasURL && hasFile {
				return images, "input"
			}
			if hasURL {
				_, payload, ok := strings.Cut(u, ";base64,")
				if !ok {
					return images, "image_url"
				}
				if _, err := base64.StdEncoding.DecodeString(payload); err != nil {
					return images, "image_url"
				}
			}
			if d, _ := block["detail"].(string); d != "" {
				switch d {
				case "low", "high", "original", "auto":
				default:
					return images, "detail"
				}
			}
			if role == "system" || role == "assistant" {
				return images, "input"
			}
			images++
		}
	}
	return images, ""
}

// newResponsesProbeServer applies responses probe acceptance rules and emits
// reasoning items and function_call outputs.
func newResponsesProbeServer(t *testing.T) *httptest.Server {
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
		if v, ok := body["temperature"].(float64); ok && (v < 0 || v > 2) {
			reject("temperature")
			return
		}
		if v, ok := body["top_p"].(float64); ok && (v < 0 || v > 1) {
			reject("top_p")
			return
		}
		if v, ok := body["top_logprobs"].(float64); ok && (v < 0 || v > 20) {
			reject("top_logprobs")
			return
		}
		if v, ok := body["max_output_tokens"].(float64); ok && v <= 0 {
			reject("max_output_tokens")
			return
		}
		if rs, ok := body["reasoning"].(map[string]any); ok {
			if effort, ok := rs["effort"].(string); ok && !responsesProbeReasoningEfforts[effort] {
				reject("reasoning")
				return
			}
		}
		if text, ok := body["text"].(map[string]any); ok {
			if format, ok := text["format"].(map[string]any); ok {
				typ, _ := format["type"].(string)
				if typ != "text" && typ != "json_object" && typ != "json_schema" {
					reject("text")
					return
				}
			}
		}
		if tools, ok := body["tools"].([]any); ok {
			seen := map[string]bool{}
			for _, raw := range tools {
				tm, _ := raw.(map[string]any)
				typ, _ := tm["type"].(string)
				name, _ := tm["name"].(string)
				switch typ {
				case "function":
					if name == "" || len(name) > 128 || !responsesProbeToolName.MatchString(name) || seen[name] {
						reject("tools")
						return
					}
					seen[name] = true
				case "custom":
					if name != "apply_patch" {
						reject("tools")
						return
					}
				}
			}
		}
		if u, ok := body["user"].(string); ok && (len(u) > 512 || !responsesProbeToolName.MatchString(u)) {
			reject("user")
			return
		}
		if responsesProbeMissingReasoningHistory(body) {
			reject("input")
			return
		}
		images, imageReject := responsesProbeVision(body)
		if imageReject != "" {
			reject(imageReject)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if images > 0 {
			text := fmt.Sprintf(`{"red_squares": %d}`, cases.VisionRedSquares*images)
			out, _ := json.Marshal(map[string]any{
				"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": text}}}},
				"status": "completed",
				"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
			})
			w.Write(out)
			return
		}
		output := []any{}
		if responsesReasoningOn(body) {
			output = append(output, map[string]any{
				"type":    "reasoning",
				"content": []any{map[string]any{"type": "reasoning_text", "text": "thinking"}},
			})
		}
		toolName := ""
		if tools, ok := body["tools"].([]any); ok && !responsesToolChoiceNone(body) {
			for _, raw := range tools {
				tm, _ := raw.(map[string]any)
				if typ, _ := tm["type"].(string); typ == "function" {
					toolName, _ = tm["name"].(string)
					break
				}
			}
		}
		if toolName != "" {
			args := `{"code":"probe","count":1,"ok":true}`
			if toolName == "get_weather" {
				args = `{"location":"Shanghai"}`
			}
			output = append(output, map[string]any{
				"type": "function_call", "id": "fc_1", "call_id": "call_1",
				"name": toolName, "arguments": args,
			})
		} else {
			output = append(output, map[string]any{
				"type":    "message",
				"content": []any{map[string]any{"type": "output_text", "text": "pong"}},
			})
		}
		status := "completed"
		if s, ok := body["input"].(string); ok && s == cases.TruncationPrompt {
			status = "incomplete"
		}
		if s, ok := body["input"].(string); ok && s == cases.JSONEscapePrompt {
			output = []any{map[string]any{
				"type":    "message",
				"content": []any{map[string]any{"type": "output_text", "text": cases.JSONEscapeExpected}},
			}}
		}
		out, _ := json.Marshal(map[string]any{
			"output": output,
			"status": status,
			"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
		w.Write(out)
	}))
}

func responsesProbeProfile() *profile.Profile {
	rejected := map[string]bool{
		"responses:probe-temperature-below":               true,
		"responses:probe-temperature-above":               true,
		"responses:probe-top_p-above":                     true,
		"responses:probe-stream-invalid":                  true,
		"responses:probe-max-tokens-0":                    true,
		"responses:probe-reasoning-effort-invalid":        true,
		"responses:probe-reasoning-history-tools-missing": true,
		"responses:probe-text-format-invalid":             true,
		"responses:probe-tool-name-129":                   true,
		"responses:probe-tool-name-invalid":               true,
		"responses:probe-tool-name-duplicate":             true,
		"responses:probe-custom-unknown":                  true,
		"responses:probe-max-tokens-below":                true,
		"responses:probe-user-513":                        true,
		"responses:probe-user-invalid":                    true,
		"responses:probe-top-logprobs-21":                 true,
		"responses:probe-image-detail-invalid":            true,
		"responses:probe-image-missing-source":            true,
		"responses:probe-image-two-sources":               true,
		"responses:probe-image-corrupt":                   true,
		"responses:probe-image-role-system":               true,
		"responses:probe-image-role-assistant":            true,
	}
	facts := map[string]map[string]string{
		"responses:probe-reasoning-effort-none":    {"reasoning_present": "false"},
		"responses:probe-reasoning-effort-low":     {"reasoning_present": "true"},
		"responses:probe-reasoning-effort-high":    {"reasoning_present": "true"},
		"responses:probe-reasoning-effort-max":     {"reasoning_present": "true"},
		"responses:probe-reasoning-effort-minimal": {"reasoning_present": "true"},
		"responses:probe-reasoning-effort-medium":  {"reasoning_present": "true"},
		"responses:probe-reasoning-effort-xhigh":   {"reasoning_present": "true"},
		"responses:probe-reasoning-effort-ultra":   {"reasoning_present": "true"},
		"responses:probe-reasoning-default":        {"reasoning_present": "true"},
		"responses:probe-thinking-budget":          {"reasoning_present": "true", "budget_exhausted": "true"},
		"responses:probe-json-escape":              {"json_escape_ok": "true"},
		"responses:probe-tool-choice-none":         {"tool_call_present": "false"},
		"responses:probe-tool-choice-required":     {"tool_call_present": "true"},
		"responses:probe-tool-choice-named":        {"tool_call_present": "true"},
		"responses:probe-tool-thinking-required":   {"tool_call_present": "true"},
		"responses:probe-multi-tool":               {"tool_call_present": "true"},
		"responses:probe-image-png":                {"image_answer_ok": "true"},
		"responses:probe-image-jpeg":               {"image_answer_ok": "true"},
		"responses:probe-image-gif":                {"image_answer_ok": "true"},
		"responses:probe-image-webp":               {"image_answer_ok": "true"},
		"responses:probe-image-detail-low":         {"image_answer_ok": "true"},
		"responses:probe-image-detail-high":        {"image_answer_ok": "true"},
		"responses:probe-image-detail-auto":        {"image_answer_ok": "true"},
		"responses:probe-image-developer-role":     {"image_answer_ok": "true"},
		"responses:probe-image-mime-mismatch":      {"image_answer_ok": "true"},
		"responses:probe-two-images":               {"image_answer_ok": "true"},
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

func TestResponsesProbesMatchProfile(t *testing.T) {
	server := newResponsesProbeServer(t)
	defer server.Close()
	serverClient := New(server.URL, "test-key", nil, false)
	probes := probeCases(serverClient, responsesProbeProfile())
	if len(probes) != 81 {
		t.Fatalf("probes = %d, want 81", len(probes))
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

func TestResponsesProbeRequestShapes(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"pong"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	checks := map[string]func(t *testing.T, b map[string]any){
		"responses:probe-temperature-0":     func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", 0) },
		"responses:probe-temperature-2":     func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", 2) },
		"responses:probe-temperature-below": func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", -0.1) },
		"responses:probe-temperature-above": func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", 2.1) },
		"responses:probe-top_p-0":           func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "top_p", 0) },
		"responses:probe-top_p-1":           func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "top_p", 1) },
		"responses:probe-top_p-above":       func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "top_p", 1.1) },
		"responses:probe-top_p-0.5":         func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "top_p", 0.5) },
		"responses:probe-stream-invalid": func(t *testing.T, b map[string]any) {
			if b["stream"] != "invalid" {
				t.Errorf("stream = %#v, want invalid", b["stream"])
			}
		},
		"responses:probe-max-tokens-0": func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "max_output_tokens", 0) },
		"responses:probe-reasoning-effort-low": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "low" {
				t.Errorf("reasoning = %#v, want effort low", b["reasoning"])
			}
		},
		"responses:probe-reasoning-effort-minimal": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "minimal" {
				t.Errorf("reasoning = %#v, want effort minimal", b["reasoning"])
			}
		},
		"responses:probe-reasoning-effort-medium": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "medium" {
				t.Errorf("reasoning = %#v, want effort medium", b["reasoning"])
			}
		},
		"responses:probe-reasoning-effort-xhigh": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "xhigh" {
				t.Errorf("reasoning = %#v, want effort xhigh", b["reasoning"])
			}
		},
		"responses:probe-reasoning-effort-ultra": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "ultra" {
				t.Errorf("reasoning = %#v, want effort ultra", b["reasoning"])
			}
		},
		"responses:probe-reasoning-default": func(t *testing.T, b map[string]any) {
			if _, ok := b["reasoning"]; ok {
				t.Errorf("reasoning = %#v, want omitted", b["reasoning"])
			}
		},
		"responses:probe-thinking-budget": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "high" {
				t.Errorf("reasoning = %#v, want effort high", b["reasoning"])
			}
			assertProbeFloat(t, b, "max_output_tokens", float64(cases.TruncationMaxTokens))
			if b["input"] != cases.TruncationPrompt {
				t.Errorf("input = %#v, want truncation prompt", b["input"])
			}
		},
		"responses:probe-json-escape": func(t *testing.T, b map[string]any) {
			text, _ := b["text"].(map[string]any)
			format, _ := text["format"].(map[string]any)
			if format["type"] != "json_object" {
				t.Errorf("text = %#v, want json_object format", b["text"])
			}
			if b["input"] != cases.JSONEscapePrompt {
				t.Errorf("input = %#v, want JSON escape prompt", b["input"])
			}
		},
		"responses:probe-reasoning-summary-auto": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["summary"] != "auto" {
				t.Errorf("reasoning = %#v, want summary auto", b["reasoning"])
			}
		},
		"responses:probe-text-format-json-schema": func(t *testing.T, b map[string]any) {
			text, _ := b["text"].(map[string]any)
			format, _ := text["format"].(map[string]any)
			if format["type"] != "json_schema" || format["name"] != "probe" {
				t.Errorf("text = %#v, want json_schema probe", b["text"])
			}
		},
		"responses:probe-tool-choice-named": func(t *testing.T, b map[string]any) {
			tc, _ := b["tool_choice"].(map[string]any)
			if tc["type"] != "function" || tc["name"] != "record" {
				t.Errorf("tool_choice = %#v, want function record", b["tool_choice"])
			}
		},
		"responses:probe-tool-thinking-required": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "high" {
				t.Errorf("reasoning = %#v, want effort high", b["reasoning"])
			}
			if b["tool_choice"] != "required" {
				t.Errorf("tool_choice = %#v, want required", b["tool_choice"])
			}
			tools, _ := b["tools"].([]any)
			if len(tools) != 1 {
				t.Errorf("tools = %#v, want 1", b["tools"])
			}
		},
		"responses:probe-compat-previous-response-id": func(t *testing.T, b map[string]any) {
			if b["previous_response_id"] != "resp_nonexistent_probe" {
				t.Errorf("previous_response_id = %v", b["previous_response_id"])
			}
		},
		"responses:probe-custom-apply-patch": func(t *testing.T, b map[string]any) {
			tools, _ := b["tools"].([]any)
			var tool map[string]any
			if len(tools) > 0 {
				tool, _ = tools[0].(map[string]any)
			}
			if tool["type"] != "custom" || tool["name"] != "apply_patch" {
				t.Errorf("tools = %#v, want custom apply_patch", b["tools"])
			}
		},
		"responses:probe-user-512": func(t *testing.T, b map[string]any) {
			if s, _ := b["user"].(string); len(s) != 512 {
				t.Errorf("user len = %d, want 512", len(s))
			}
		},
		"responses:probe-max-tokens-below": func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "max_output_tokens", -1) },
		"responses:probe-image-png": func(t *testing.T, b map[string]any) {
			items := responsesInputItems(t, b)
			if len(items) != 1 {
				t.Fatalf("input items = %d, want 1", len(items))
			}
			item, _ := items[0].(map[string]any)
			if item["role"] != "user" {
				t.Errorf("role = %v, want user", item["role"])
			}
			imgs := responsesImageBlocks(items)
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			if u, _ := imgs[0]["image_url"].(string); !strings.HasPrefix(u, "data:image/png;base64,") {
				t.Errorf("image_url prefix = %q", u[:min(len(u), 30)])
			}
			if imgs[0]["detail"] != "original" {
				t.Errorf("detail = %v, want original", imgs[0]["detail"])
			}
			if !responsesHasInputText(items, cases.VisionSinglePrompt) {
				t.Errorf("missing VisionSinglePrompt input_text")
			}
		},
		"responses:probe-image-webp": func(t *testing.T, b map[string]any) {
			imgs := responsesImageBlocks(responsesInputItems(t, b))
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			if u, _ := imgs[0]["image_url"].(string); !strings.HasPrefix(u, "data:image/webp;base64,") {
				t.Errorf("image_url prefix = %q", u[:min(len(u), 30)])
			}
		},
		"responses:probe-image-detail-low": func(t *testing.T, b map[string]any) {
			imgs := responsesImageBlocks(responsesInputItems(t, b))
			if len(imgs) != 1 || imgs[0]["detail"] != "low" {
				t.Errorf("image blocks = %#v, want detail low", imgs)
			}
		},
		"responses:probe-image-detail-invalid": func(t *testing.T, b map[string]any) {
			imgs := responsesImageBlocks(responsesInputItems(t, b))
			if len(imgs) != 1 || imgs[0]["detail"] != "invalid_detail" {
				t.Errorf("image blocks = %#v, want detail invalid_detail", imgs)
			}
		},
		"responses:probe-image-developer-role": func(t *testing.T, b map[string]any) {
			items := responsesInputItems(t, b)
			item, _ := items[0].(map[string]any)
			if item["role"] != "developer" {
				t.Errorf("role = %v, want developer", item["role"])
			}
			if len(responsesImageBlocks(items)) != 1 {
				t.Errorf("image blocks = %d, want 1", len(responsesImageBlocks(items)))
			}
		},
		"responses:probe-image-mime-mismatch": func(t *testing.T, b map[string]any) {
			imgs := responsesImageBlocks(responsesInputItems(t, b))
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			if u, _ := imgs[0]["image_url"].(string); !strings.HasPrefix(u, "data:image/jpeg;base64,iVBOR") {
				t.Errorf("image_url prefix = %q", u[:min(len(u), 30)])
			}
		},
		"responses:probe-image-missing-source": func(t *testing.T, b map[string]any) {
			imgs := responsesImageBlocks(responsesInputItems(t, b))
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			if _, ok := imgs[0]["image_url"]; ok {
				t.Errorf("missing-source block unexpectedly has image_url")
			}
			if _, ok := imgs[0]["file_id"]; ok {
				t.Errorf("missing-source block unexpectedly has file_id")
			}
		},
		"responses:probe-image-two-sources": func(t *testing.T, b map[string]any) {
			imgs := responsesImageBlocks(responsesInputItems(t, b))
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			if _, ok := imgs[0]["image_url"].(string); !ok {
				t.Errorf("two-sources block missing image_url")
			}
			if imgs[0]["file_id"] != "file-api-probe" {
				t.Errorf("file_id = %v, want file-api-probe", imgs[0]["file_id"])
			}
		},
		"responses:probe-two-images": func(t *testing.T, b map[string]any) {
			items := responsesInputItems(t, b)
			if len(responsesImageBlocks(items)) != 2 {
				t.Errorf("image blocks = %d, want 2", len(responsesImageBlocks(items)))
			}
			if !responsesHasInputText(items, cases.VisionTwoPrompt) {
				t.Errorf("missing VisionTwoPrompt input_text")
			}
		},
		"responses:probe-image-corrupt": func(t *testing.T, b map[string]any) {
			imgs := responsesImageBlocks(responsesInputItems(t, b))
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			if u, _ := imgs[0]["image_url"].(string); !strings.Contains(u, "not-valid-base64") {
				t.Errorf("corrupt image_url = %q", u)
			}
		},
		"responses:probe-image-role-system": func(t *testing.T, b map[string]any) {
			items := responsesInputItems(t, b)
			if len(items) != 2 {
				t.Fatalf("input items = %d, want 2", len(items))
			}
			first, _ := items[0].(map[string]any)
			if first["role"] != "system" || len(responsesImageBlocks([]any{first})) != 1 {
				t.Errorf("first item = %#v, want system with image", first)
			}
			second, _ := items[1].(map[string]any)
			if second["role"] != "user" || !responsesHasInputText(items[1:], "Reply with OK.") {
				t.Errorf("second item = %#v, want user Reply with OK.", second)
			}
		},
		"responses:probe-image-role-assistant": func(t *testing.T, b map[string]any) {
			items := responsesInputItems(t, b)
			if len(items) != 2 {
				t.Fatalf("input items = %d, want 2", len(items))
			}
			if !responsesHasInputText(items[:1], "Reply with OK.") {
				t.Errorf("first item missing Reply with OK.")
			}
			second, _ := items[1].(map[string]any)
			if second["role"] != "assistant" || len(responsesImageBlocks([]any{second})) != 1 {
				t.Errorf("second item = %#v, want assistant with image", second)
			}
		},
		"responses:probe-reasoning-history-tools": func(t *testing.T, b map[string]any) {
			rs, _ := b["reasoning"].(map[string]any)
			if rs["effort"] != "high" {
				t.Errorf("reasoning = %#v, want effort high", b["reasoning"])
			}
			if tools, _ := b["tools"].([]any); len(tools) != 1 {
				t.Errorf("tools = %#v, want 1", b["tools"])
			}
			items := responsesInputItems(t, b)
			if len(items) != 4 {
				t.Fatalf("input items = %d, want 4", len(items))
			}
			var reasoning, call, output bool
			for _, raw := range items {
				it, _ := raw.(map[string]any)
				switch it["type"] {
				case "reasoning":
					reasoning = true
					blocks, _ := it["content"].([]any)
					if len(blocks) != 1 {
						t.Errorf("reasoning content = %#v, want 1 block", it["content"])
					} else if block, _ := blocks[0].(map[string]any); block["type"] != "reasoning_text" || block["text"] == "" {
						t.Errorf("reasoning block = %#v, want non-empty reasoning_text", block)
					}
				case "function_call":
					call = true
					if it["call_id"] != "call_probe_1" || it["name"] != "record" {
						t.Errorf("function_call = %#v", it)
					}
				case "function_call_output":
					output = true
					if it["call_id"] != "call_probe_1" {
						t.Errorf("function_call_output = %#v", it)
					}
				}
			}
			if !reasoning || !call || !output {
				t.Errorf("history items reasoning=%v call=%v output=%v, want all", reasoning, call, output)
			}
		},
		"responses:probe-reasoning-history-tools-missing": func(t *testing.T, b map[string]any) {
			items := responsesInputItems(t, b)
			if len(items) != 3 {
				t.Fatalf("input items = %d, want 3", len(items))
			}
			for _, raw := range items {
				if it, _ := raw.(map[string]any); it["type"] == "reasoning" {
					t.Errorf("missing-history probe unexpectedly carries reasoning item")
				}
			}
		},
		"responses:probe-reasoning-history-no-tools": func(t *testing.T, b map[string]any) {
			if _, ok := b["tools"]; ok {
				t.Errorf("tools present in no-tools probe")
			}
			items := responsesInputItems(t, b)
			if len(items) != 4 {
				t.Fatalf("input items = %d, want 4", len(items))
			}
			reasoning := false
			for _, raw := range items {
				if it, _ := raw.(map[string]any); it["type"] == "reasoning" {
					reasoning = true
				}
			}
			if !reasoning {
				t.Error("missing reasoning item in no-tools history")
			}
		},
		"responses:probe-tool-history-continuation": func(t *testing.T, b map[string]any) {
			if rs, _ := b["reasoning"].(map[string]any); rs["effort"] != "none" {
				t.Errorf("reasoning = %#v, want effort none", b["reasoning"])
			}
			if tools, _ := b["tools"].([]any); len(tools) != 1 {
				t.Errorf("tools = %#v, want 1", b["tools"])
			}
			items := responsesInputItems(t, b)
			if len(items) != 5 {
				t.Fatalf("input items = %d, want 5", len(items))
			}
			first, _ := items[0].(map[string]any)
			call, _ := items[1].(map[string]any)
			output, _ := items[2].(map[string]any)
			assistant, _ := items[3].(map[string]any)
			last, _ := items[4].(map[string]any)
			if first["role"] != "user" || call["type"] != "function_call" || call["call_id"] != "call_hist_1" ||
				output["type"] != "function_call_output" || output["call_id"] != "call_hist_1" ||
				assistant["role"] != "assistant" || last["role"] != "user" {
				t.Errorf("input items = %#v, want user/function_call/function_call_output/assistant/user history", items)
			}
		},
	}
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		byID[c.ID()] = c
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

func assertProbeFloat(t *testing.T, body map[string]any, key string, want float64) {
	t.Helper()
	got, ok := body[key].(float64)
	if !ok || got != want {
		t.Errorf("%s = %v, want %v", key, body[key], want)
	}
}

func responsesInputItems(t *testing.T, body map[string]any) []any {
	t.Helper()
	items, ok := body["input"].([]any)
	if !ok {
		t.Fatalf("input = %#v, want array", body["input"])
	}
	return items
}

func responsesImageBlocks(items []any) []map[string]any {
	var out []map[string]any
	for _, rawItem := range items {
		item, _ := rawItem.(map[string]any)
		blocks, _ := item["content"].([]any)
		for _, rawBlock := range blocks {
			block, _ := rawBlock.(map[string]any)
			if block["type"] == "input_image" {
				out = append(out, block)
			}
		}
	}
	return out
}

func responsesHasInputText(items []any, text string) bool {
	for _, rawItem := range items {
		item, _ := rawItem.(map[string]any)
		blocks, _ := item["content"].([]any)
		for _, rawBlock := range blocks {
			block, _ := rawBlock.(map[string]any)
			if block["type"] == "input_text" && block["text"] == text {
				return true
			}
		}
	}
	return false
}

func TestResponsesProbeObservationOnly(t *testing.T) {
	server := newResponsesProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		byID[c.ID()] = c
	}
	accepted := byID["responses:probe-temperature-2"].Run(context.Background(), "m")
	if accepted.Verdict != registry.VerdictInconclusive || !strings.Contains(accepted.Detail, "observed accepted") {
		t.Errorf("accepted observation = %+v, want INCONCLUSIVE observed accepted", accepted)
	}
	rejected := byID["responses:probe-temperature-above"].Run(context.Background(), "m")
	if rejected.Verdict != registry.VerdictInconclusive || !strings.Contains(rejected.Detail, "observed rejected") {
		t.Errorf("rejected observation = %+v, want INCONCLUSIVE observed rejected", rejected)
	}
}

func TestResponsesProbeReasoningFactMismatch(t *testing.T) {
	// Server accepts the request but never returns a reasoning output item.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"pong"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, responsesProbeProfile()) {
		if c.ID() != "responses:probe-reasoning-effort-high" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact reasoning_present") {
			t.Errorf("res = %+v, want FAIL fact reasoning_present", res)
		}
		return
	}
	t.Fatal("responses:probe-reasoning-effort-high not found")
}

func TestResponsesProbeImageFactMismatch(t *testing.T) {
	// Server accepts the request but answers the wrong count.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"{\"red_squares\": 2}"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, responsesProbeProfile()) {
		if c.ID() != "responses:probe-image-png" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact image_answer_ok") {
			t.Errorf("res = %+v, want FAIL fact image_answer_ok", res)
		}
		return
	}
	t.Fatal("responses:probe-image-png not found")
}
