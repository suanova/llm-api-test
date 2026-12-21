package messages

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

var messagesProbeUserID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

var messagesProbeReasoningEfforts = map[string]bool{
	"low": true, "high": true, "max": true,
	"minimal": true, "medium": true, "xhigh": true, "ultra": true,
}

// messagesProbeToolChoiceType returns the tool_choice type string.
func messagesProbeToolChoiceType(body map[string]any) string {
	switch v := body["tool_choice"].(type) {
	case string:
		return v
	case map[string]any:
		t, _ := v["type"].(string)
		return t
	}
	return ""
}

// messagesProbeMissingReasoningHistory reports whether a thinking-on tool
// request carries a tool_use/tool_result history without a thinking block.
func messagesProbeMissingReasoningHistory(body map[string]any) bool {
	th, ok := body["thinking"].(map[string]any)
	if !ok {
		return false
	}
	if typ, _ := th["type"].(string); typ != "enabled" {
		return false
	}
	tools, _ := body["tools"].([]any)
	if len(tools) == 0 {
		return false
	}
	msgs, _ := body["messages"].([]any)
	hasThinking, hasToolUse, hasToolResult := false, false, false
	for _, raw := range msgs {
		msg, _ := raw.(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, rawBlock := range blocks {
			block, _ := rawBlock.(map[string]any)
			switch block["type"] {
			case "thinking":
				hasThinking = true
			case "tool_use":
				hasToolUse = true
			case "tool_result":
				hasToolResult = true
			}
		}
	}
	return hasToolUse && hasToolResult && !hasThinking
}

func messagesProbeVision(body map[string]any) (int, string) {
	images := 0
	msgs, _ := body["messages"].([]any)
	for _, rawMsg := range msgs {
		mm, _ := rawMsg.(map[string]any)
		role, _ := mm["role"].(string)
		blocks, _ := mm["content"].([]any)
		for _, rawBlock := range blocks {
			bm, _ := rawBlock.(map[string]any)
			if bm["type"] != "image" {
				continue
			}
			src, _ := bm["source"].(map[string]any)
			data, _ := src["data"].(string)
			if _, err := base64.StdEncoding.DecodeString(data); err != nil {
				return images, "image"
			}
			if role == "system" || role == "assistant" {
				return images, "messages"
			}
			images++
		}
	}
	return images, ""
}

// newMessagesProbeServer applies messages probe acceptance rules and emits
// thinking and tool_use content blocks.
func newMessagesProbeServer(t *testing.T) *httptest.Server {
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
		if s, ok := body["stop_sequences"].([]any); ok && len(s) > 16 {
			reject("stop_sequences")
			return
		}
		if v, ok := body["max_tokens"].(float64); ok && v <= 0 {
			reject("max_tokens")
			return
		}
		if th, ok := body["thinking"].(map[string]any); ok {
			typ, _ := th["type"].(string)
			if typ != "enabled" && typ != "disabled" {
				reject("thinking")
				return
			}
		}
		if oc, ok := body["output_config"].(map[string]any); ok {
			eff, _ := oc["effort"].(string)
			if !messagesProbeReasoningEfforts[eff] {
				reject("output_config")
				return
			}
		}
		if md, ok := body["metadata"].(map[string]any); ok {
			if uid, ok := md["user_id"].(string); ok && (len(uid) > 512 || !messagesProbeUserID.MatchString(uid)) {
				reject("metadata")
				return
			}
		}
		if messagesProbeMissingReasoningHistory(body) {
			reject("messages")
			return
		}
		images, imageReject := messagesProbeVision(body)
		if imageReject != "" {
			reject(imageReject)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if images > 0 {
			out, _ := json.Marshal(map[string]any{
				"content":     []any{map[string]any{"type": "text", "text": fmt.Sprintf(`{"red_squares": %d}`, cases.VisionRedSquares*images)}},
				"stop_reason": "end_turn",
				"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
			})
			w.Write(out)
			return
		}
		thinkingOn := true
		if th, ok := body["thinking"].(map[string]any); ok {
			if typ, _ := th["type"].(string); typ == "disabled" {
				thinkingOn = false
			}
		}
		blocks := []any{}
		if thinkingOn {
			blocks = append(blocks, map[string]any{"type": "thinking", "thinking": "thinking"})
		}
		toolName := ""
		if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
			if tm, ok := tools[0].(map[string]any); ok {
				toolName, _ = tm["name"].(string)
			}
		}
		stopReason := "end_turn"
		if msgs, ok := body["messages"].([]any); ok && len(msgs) > 0 {
			if first, ok := msgs[0].(map[string]any); ok && first["content"] == cases.TruncationPrompt {
				stopReason = "max_tokens"
			}
		}
		if toolName != "" && messagesProbeToolChoiceType(body) != "none" {
			input := map[string]any{"code": "probe", "count": 1, "ok": true}
			if toolName == "get_weather" {
				input = map[string]any{"location": "Shanghai"}
			}
			blocks = append(blocks, map[string]any{"type": "tool_use", "id": "tu1", "name": toolName, "input": input})
			stopReason = "tool_use"
		} else {
			blocks = append(blocks, map[string]any{"type": "text", "text": "pong"})
		}
		out, _ := json.Marshal(map[string]any{
			"content":     blocks,
			"stop_reason": stopReason,
			"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
		w.Write(out)
	}))
}

func messagesProbeProfile() *profile.Profile {
	rejected := map[string]bool{
		"messages:probe-temperature-below":               true,
		"messages:probe-temperature-above":               true,
		"messages:probe-top_p-above":                     true,
		"messages:probe-stop-17":                         true,
		"messages:probe-max-tokens-0":                    true,
		"messages:probe-stream-invalid":                  true,
		"messages:probe-output-config-effort-invalid":    true,
		"messages:probe-reasoning-history-tools-missing": true,
		"messages:probe-compat-metadata-user-id-invalid": true,
		"messages:probe-max-tokens-below":                true,
		"messages:probe-image-corrupt":                   true,
		"messages:probe-image-role-system":               true,
		"messages:probe-image-role-assistant":            true,
	}
	facts := map[string]map[string]string{
		"messages:probe-thinking-disabled":            {"reasoning_present": "false"},
		"messages:probe-thinking-enabled":             {"reasoning_present": "true"},
		"messages:probe-thinking-default":             {"reasoning_present": "true"},
		"messages:probe-thinking-budget-ignored":      {"reasoning_present": "true"},
		"messages:probe-thinking-budget":              {"reasoning_present": "true", "budget_exhausted": "true"},
		"messages:probe-output-config-effort-low":     {"reasoning_present": "true"},
		"messages:probe-output-config-effort-high":    {"reasoning_present": "true"},
		"messages:probe-output-config-effort-max":     {"reasoning_present": "true"},
		"messages:probe-output-config-effort-minimal": {"reasoning_present": "true"},
		"messages:probe-output-config-effort-medium":  {"reasoning_present": "true"},
		"messages:probe-output-config-effort-xhigh":   {"reasoning_present": "true"},
		"messages:probe-output-config-effort-ultra":   {"reasoning_present": "true"},
		"messages:probe-image-png":                    {"image_answer_ok": "true"},
		"messages:probe-image-jpeg":                   {"image_answer_ok": "true"},
		"messages:probe-image-gif":                    {"image_answer_ok": "true"},
		"messages:probe-image-webp":                   {"image_answer_ok": "true"},
		"messages:probe-image-mime-mismatch":          {"image_answer_ok": "true"},
		"messages:probe-two-images":                   {"image_answer_ok": "true"},
		"messages:probe-tool-choice-none":             {"tool_call_present": "false"},
		"messages:probe-tool-choice-any":              {"tool_call_present": "true"},
		"messages:probe-tool-choice-named":            {"tool_call_present": "true"},
		"messages:probe-tool-thinking-any":            {"tool_call_present": "true"},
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

func TestMessagesProbesMatchProfile(t *testing.T) {
	server := newMessagesProbeServer(t)
	defer server.Close()
	serverClient := New(server.URL, "test-key", nil, false)
	probes := probeCases(serverClient, messagesProbeProfile())
	if len(probes) != 55 {
		t.Fatalf("probes = %d, want 55", len(probes))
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

func TestMessagesProbeRequestShapes(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	checks := map[string]func(t *testing.T, b map[string]any){
		"messages:probe-temperature-0":     func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 0) },
		"messages:probe-temperature-1":     func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 1) },
		"messages:probe-temperature-below": func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", -0.1) },
		"messages:probe-temperature-1-1":   func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 1.1) },
		"messages:probe-temperature-2":     func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 2) },
		"messages:probe-temperature-above": func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 2.1) },
		"messages:probe-top_p-0":           func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "top_p", 0) },
		"messages:probe-top_p-1":           func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "top_p", 1) },
		"messages:probe-top_p-above":       func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "top_p", 1.1) },
		"messages:probe-top_p-0.5":         func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "top_p", 0.5) },
		"messages:probe-stop-16": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop_sequences"].([]any); !ok || len(s) != 16 {
				t.Errorf("stop_sequences = %#v, want 16 items", b["stop_sequences"])
			}
		},
		"messages:probe-stop-17": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop_sequences"].([]any); !ok || len(s) != 17 {
				t.Errorf("stop_sequences = %#v, want 17 items", b["stop_sequences"])
			}
		},
		"messages:probe-stop-1": func(t *testing.T, b map[string]any) {
			s, ok := b["stop_sequences"].([]any)
			if !ok || len(s) != 1 || s[0] != "STOP" {
				t.Errorf("stop_sequences = %#v, want [STOP]", b["stop_sequences"])
			}
		},
		"messages:probe-stream-invalid": func(t *testing.T, b map[string]any) {
			if b["stream"] != "invalid" {
				t.Errorf("stream = %#v, want invalid", b["stream"])
			}
		},
		"messages:probe-max-tokens-0": func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "max_tokens", 0) },
		"messages:probe-thinking-enabled": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want enabled", b["thinking"])
			}
		},
		"messages:probe-thinking-default": func(t *testing.T, b map[string]any) {
			if _, ok := b["thinking"]; ok {
				t.Errorf("thinking present: %#v", b["thinking"])
			}
		},
		"messages:probe-thinking-budget-ignored": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["budget_tokens"] != float64(1) {
				t.Errorf("thinking = %#v, want budget_tokens 1", b["thinking"])
			}
		},
		"messages:probe-thinking-budget": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want enabled", b["thinking"])
			}
			assertMessagesProbeFloat(t, b, "max_tokens", float64(cases.TruncationMaxTokens))
			role, content := messagesBlocksAt(t, b, 0)
			if role != "user" {
				t.Errorf("role = %q, want user", role)
			}
			msgs, _ := b["messages"].([]any)
			first, _ := msgs[0].(map[string]any)
			if content != nil || first["content"] != cases.TruncationPrompt {
				t.Errorf("first message = %#v, want truncation prompt", first)
			}
		},
		"messages:probe-output-config-effort-high": func(t *testing.T, b map[string]any) {
			oc, _ := b["output_config"].(map[string]any)
			if oc["effort"] != "high" {
				t.Errorf("output_config = %#v, want effort high", b["output_config"])
			}
		},
		"messages:probe-output-config-effort-minimal": func(t *testing.T, b map[string]any) {
			oc, _ := b["output_config"].(map[string]any)
			if oc["effort"] != "minimal" {
				t.Errorf("output_config = %#v, want effort minimal", b["output_config"])
			}
		},
		"messages:probe-output-config-effort-medium": func(t *testing.T, b map[string]any) {
			oc, _ := b["output_config"].(map[string]any)
			if oc["effort"] != "medium" {
				t.Errorf("output_config = %#v, want effort medium", b["output_config"])
			}
		},
		"messages:probe-output-config-effort-xhigh": func(t *testing.T, b map[string]any) {
			oc, _ := b["output_config"].(map[string]any)
			if oc["effort"] != "xhigh" {
				t.Errorf("output_config = %#v, want effort xhigh", b["output_config"])
			}
		},
		"messages:probe-output-config-effort-ultra": func(t *testing.T, b map[string]any) {
			oc, _ := b["output_config"].(map[string]any)
			if oc["effort"] != "ultra" {
				t.Errorf("output_config = %#v, want effort ultra", b["output_config"])
			}
		},
		"messages:probe-tool-thinking-any": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want enabled", b["thinking"])
			}
			tc, _ := b["tool_choice"].(map[string]any)
			if tc["type"] != "any" {
				t.Errorf("tool_choice = %#v, want type any", b["tool_choice"])
			}
			if tools, _ := b["tools"].([]any); len(tools) != 1 {
				t.Errorf("tools = %#v, want 1", b["tools"])
			}
		},
		"messages:probe-tool-choice-named": func(t *testing.T, b map[string]any) {
			tc, _ := b["tool_choice"].(map[string]any)
			if tc["type"] != "tool" || tc["name"] != "record" {
				t.Errorf("tool_choice = %#v, want tool record", b["tool_choice"])
			}
		},
		"messages:probe-compat-top-k": func(t *testing.T, b map[string]any) {
			assertMessagesProbeFloat(t, b, "top_k", 3)
		},
		"messages:probe-compat-metadata-user-id": func(t *testing.T, b map[string]any) {
			md, _ := b["metadata"].(map[string]any)
			if md["user_id"] != "probe" {
				t.Errorf("metadata = %#v, want user_id probe", b["metadata"])
			}
		},
		"messages:probe-compat-metadata-user-id-invalid": func(t *testing.T, b map[string]any) {
			md, _ := b["metadata"].(map[string]any)
			if md["user_id"] != "bad user@id" {
				t.Errorf("metadata = %#v, want invalid user_id", b["metadata"])
			}
		},
		"messages:probe-max-tokens-below": func(t *testing.T, b map[string]any) {
			assertMessagesProbeFloat(t, b, "max_tokens", -1)
		},
		"messages:probe-image-png": func(t *testing.T, b map[string]any) {
			role, blocks := messagesBlocksAt(t, b, 0)
			if role != "user" {
				t.Errorf("role = %q, want user", role)
			}
			imgs := messagesImageBlocks(blocks)
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			src, _ := imgs[0]["source"].(map[string]any)
			if src["type"] != "base64" || src["media_type"] != "image/png" || src["data"] == "" {
				t.Errorf("source = %#v, want base64 image/png with data", src)
			}
			if tb := messagesBlockByType(blocks, "text"); tb == nil || tb["text"] != cases.VisionSinglePrompt {
				t.Errorf("text block = %#v, want VisionSinglePrompt", tb)
			}
		},
		"messages:probe-image-webp": func(t *testing.T, b map[string]any) {
			_, blocks := messagesBlocksAt(t, b, 0)
			imgs := messagesImageBlocks(blocks)
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			src, _ := imgs[0]["source"].(map[string]any)
			if src["media_type"] != "image/webp" {
				t.Errorf("media_type = %v, want image/webp", src["media_type"])
			}
		},
		"messages:probe-image-mime-mismatch": func(t *testing.T, b map[string]any) {
			_, blocks := messagesBlocksAt(t, b, 0)
			imgs := messagesImageBlocks(blocks)
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			src, _ := imgs[0]["source"].(map[string]any)
			if src["media_type"] != "image/jpeg" {
				t.Errorf("media_type = %v, want image/jpeg", src["media_type"])
			}
			if data, _ := src["data"].(string); !strings.HasPrefix(data, "iVBOR") {
				t.Errorf("data prefix = %q, want PNG base64", data[:min(len(data), 20)])
			}
		},
		"messages:probe-two-images": func(t *testing.T, b map[string]any) {
			_, blocks := messagesBlocksAt(t, b, 0)
			if len(messagesImageBlocks(blocks)) != 2 {
				t.Errorf("image blocks = %d, want 2", len(messagesImageBlocks(blocks)))
			}
			if tb := messagesBlockByType(blocks, "text"); tb == nil || tb["text"] != cases.VisionTwoPrompt {
				t.Errorf("text block = %#v, want VisionTwoPrompt", tb)
			}
		},
		"messages:probe-image-corrupt": func(t *testing.T, b map[string]any) {
			_, blocks := messagesBlocksAt(t, b, 0)
			imgs := messagesImageBlocks(blocks)
			if len(imgs) != 1 {
				t.Fatalf("image blocks = %d, want 1", len(imgs))
			}
			src, _ := imgs[0]["source"].(map[string]any)
			if data, _ := src["data"].(string); !strings.Contains(data, "not-valid-base64") {
				t.Errorf("corrupt data = %q", data)
			}
		},
		"messages:probe-image-role-system": func(t *testing.T, b map[string]any) {
			role, blocks := messagesBlocksAt(t, b, 0)
			if role != "system" || len(messagesImageBlocks(blocks)) != 1 {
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
		"messages:probe-image-role-assistant": func(t *testing.T, b map[string]any) {
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 2 {
				t.Fatalf("messages len = %d, want 2", len(msgs))
			}
			first, _ := msgs[0].(map[string]any)
			if first["role"] != "user" || first["content"] != "Reply with OK." {
				t.Errorf("first message = %#v, want user Reply with OK.", first)
			}
			role, blocks := messagesBlocksAt(t, b, 1)
			if role != "assistant" || len(messagesImageBlocks(blocks)) != 1 {
				t.Errorf("second message role=%q blocks=%#v, want assistant with image", role, blocks)
			}
		},
		"messages:probe-reasoning-history-tools": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want enabled", b["thinking"])
			}
			if tools, _ := b["tools"].([]any); len(tools) != 1 {
				t.Errorf("tools = %#v, want 1", b["tools"])
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("messages len = %d, want 3", len(msgs))
			}
			role, blocks := messagesBlocksAt(t, b, 1)
			if role != "assistant" {
				t.Errorf("assistant role = %q", role)
			}
			if tb := messagesBlockByType(blocks, "thinking"); tb == nil || tb["thinking"] == "" || tb["signature"] == "" {
				t.Errorf("assistant thinking block = %#v, want thinking and signature", tb)
			}
			tu := messagesBlockByType(blocks, "tool_use")
			if tu == nil || tu["id"] != "call_probe_1" || tu["name"] != "record" {
				t.Errorf("assistant tool_use = %#v", tu)
			}
			lastRole, lastBlocks := messagesBlocksAt(t, b, 2)
			if lastRole != "user" {
				t.Errorf("tool result role = %q, want user", lastRole)
			}
			tr := messagesBlockByType(lastBlocks, "tool_result")
			if tr == nil || tr["tool_use_id"] != "call_probe_1" {
				t.Errorf("tool_result = %#v, want tool_use_id call_probe_1", tr)
			}
		},
		"messages:probe-reasoning-history-tools-missing": func(t *testing.T, b map[string]any) {
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("messages len = %d, want 3", len(msgs))
			}
			_, blocks := messagesBlocksAt(t, b, 1)
			if messagesBlockByType(blocks, "thinking") != nil {
				t.Errorf("missing-history probe unexpectedly carries thinking block")
			}
			if messagesBlockByType(blocks, "tool_use") == nil {
				t.Errorf("assistant blocks = %#v, want tool_use", blocks)
			}
		},
		"messages:probe-reasoning-history-no-tools": func(t *testing.T, b map[string]any) {
			if _, ok := b["tools"]; ok {
				t.Errorf("tools present in no-tools probe")
			}
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want enabled", b["thinking"])
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("messages len = %d, want 3", len(msgs))
			}
			_, blocks := messagesBlocksAt(t, b, 1)
			if messagesBlockByType(blocks, "thinking") == nil || messagesBlockByType(blocks, "text") == nil {
				t.Errorf("assistant blocks = %#v, want thinking and text", blocks)
			}
		},
		"messages:probe-tool-history-continuation": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "disabled" {
				t.Errorf("thinking = %#v, want disabled", b["thinking"])
			}
			if tools, _ := b["tools"].([]any); len(tools) != 1 {
				t.Errorf("tools = %#v, want 1", b["tools"])
			}
			msgs, _ := b["messages"].([]any)
			if len(msgs) != 5 {
				t.Fatalf("messages len = %d, want 5", len(msgs))
			}
			roles := []string{"user", "assistant", "user", "assistant", "user"}
			for i, want := range roles {
				msg, _ := msgs[i].(map[string]any)
				if msg["role"] != want {
					t.Errorf("messages[%d].role = %v, want %s", i, msg["role"], want)
				}
			}
			_, assistantBlocks := messagesBlocksAt(t, b, 1)
			toolUse := messagesBlockByType(assistantBlocks, "tool_use")
			if toolUse == nil || toolUse["id"] != "call_hist_1" {
				t.Errorf("assistant tool_use = %#v, want id call_hist_1", toolUse)
			}
			_, resultBlocks := messagesBlocksAt(t, b, 2)
			toolResult := messagesBlockByType(resultBlocks, "tool_result")
			if toolResult == nil || toolResult["tool_use_id"] != "call_hist_1" {
				t.Errorf("tool_result = %#v, want tool_use_id call_hist_1", toolResult)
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

func assertMessagesProbeFloat(t *testing.T, body map[string]any, key string, want float64) {
	t.Helper()
	got, ok := body[key].(float64)
	if !ok || got != want {
		t.Errorf("%s = %v, want %v", key, body[key], want)
	}
}

func messagesBlocksAt(t *testing.T, body map[string]any, idx int) (string, []any) {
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

func messagesBlockByType(blocks []any, typ string) map[string]any {
	for _, raw := range blocks {
		bm, _ := raw.(map[string]any)
		if bm["type"] == typ {
			return bm
		}
	}
	return nil
}

func messagesImageBlocks(blocks []any) []map[string]any {
	var out []map[string]any
	for _, raw := range blocks {
		bm, _ := raw.(map[string]any)
		if bm["type"] == "image" {
			out = append(out, bm)
		}
	}
	return out
}

func TestMessagesProbeObservationOnly(t *testing.T) {
	server := newMessagesProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		byID[c.ID()] = c
	}
	accepted := byID["messages:probe-temperature-1"].Run(context.Background(), "m")
	if accepted.Verdict != registry.VerdictInconclusive || !strings.Contains(accepted.Detail, "observed accepted") {
		t.Errorf("accepted observation = %+v, want INCONCLUSIVE observed accepted", accepted)
	}
	rejected := byID["messages:probe-temperature-above"].Run(context.Background(), "m")
	if rejected.Verdict != registry.VerdictInconclusive || !strings.Contains(rejected.Detail, "observed rejected") {
		t.Errorf("rejected observation = %+v, want INCONCLUSIVE observed rejected", rejected)
	}
}

func TestMessagesProbeThinkingFactMismatch(t *testing.T) {
	// Server accepts the request but never returns a thinking block.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, messagesProbeProfile()) {
		if c.ID() != "messages:probe-thinking-enabled" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact reasoning_present") {
			t.Errorf("res = %+v, want FAIL fact reasoning_present", res)
		}
		return
	}
	t.Fatal("messages:probe-thinking-enabled not found")
}

func TestMessagesProbeImageFactMismatch(t *testing.T) {
	// Server accepts the request but answers the wrong count.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"{\"red_squares\": 2}"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, messagesProbeProfile()) {
		if c.ID() != "messages:probe-image-png" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact image_answer_ok") {
			t.Errorf("res = %+v, want FAIL fact image_answer_ok", res)
		}
		return
	}
	t.Fatal("messages:probe-image-png not found")
}
