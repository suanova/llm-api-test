package cmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/chat"
	"llm-api-test/internal/messages"
	"llm-api-test/internal/responses"
	"llm-api-test/internal/runner"
)

// writeConfig writes a minimal config file pointing at the given base URL.
func writeConfig(t *testing.T, dir, baseURL string) string {
	t.Helper()
	path := filepath.Join(dir, "config.yaml")
	content := fmt.Sprintf("base_url: %s\napi_key: test-key\nmodels: [m1]\ncontract_reviewed: true\n", baseURL)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// runRoot executes the CLI with the given args and returns the exit code.
func runRoot(t *testing.T, args ...string) (int, string) {
	t.Helper()
	exitCode = 0
	root := NewRoot()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(args)
	err := root.Execute()
	if err != nil {
		return 2, buf.String()
	}
	return exitCode, buf.String()
}

// probeRangeReject applies the baseline mock's parameter ranges for the probe
// matrix, returning the rejection message and param name when out of range.
func probeRangeReject(path string, raw map[string]json.RawMessage) (msg, param string) {
	num := func(key string) (float64, bool) {
		v, ok := raw[key]
		if !ok {
			return 0, false
		}
		var f float64
		if json.Unmarshal(v, &f) != nil {
			return 0, false
		}
		return f, true
	}
	if f, ok := num("temperature"); ok {
		if f < 0 || f > 2 {
			return "temperature out of range", "temperature"
		}
	}
	if f, ok := num("top_p"); ok && (f < 0 || f > 1) {
		return "top_p out of range", "top_p"
	}
	for _, key := range []string{"stop", "stop_sequences"} {
		if v, ok := raw[key]; ok {
			var items []json.RawMessage
			if json.Unmarshal(v, &items) == nil && len(items) > 16 {
				return key + " too long", key
			}
		}
	}
	if f, ok := num("top_logprobs"); ok && (f < 0 || f > 20) {
		return "top_logprobs out of range", "top_logprobs"
	}
	for _, key := range []string{"max_completion_tokens", "max_output_tokens", "max_tokens"} {
		if v, ok := raw[key]; ok {
			var n int
			if json.Unmarshal(v, &n) == nil && n <= 0 {
				return key + " must be positive", key
			}
		}
	}
	if strings.HasSuffix(path, "/chat/completions") {
		if v, ok := raw["max_tokens"]; ok {
			var n int
			if json.Unmarshal(v, &n) == nil && n > 393216 {
				return "max_tokens out of range", "max_tokens"
			}
		}
	}
	return "", ""
}

// probeStreamReject rejects a non-boolean stream value before typed decode.
func probeStreamReject(raw map[string]json.RawMessage) (msg, param string) {
	if v, ok := raw["stream"]; ok {
		var b bool
		if json.Unmarshal(v, &b) != nil {
			return "stream must be boolean", "stream"
		}
	}
	return "", ""
}

var (
	probeToolNameRe   = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	probeReasoningSet = map[string]bool{"none": true, "low": true, "high": true, "max": true, "minimal": true, "medium": true, "xhigh": true, "ultra": true}
)

// rawStringValue decodes a string-valued member from a raw JSON object.
func rawStringValue(raw map[string]json.RawMessage, key string) (string, bool) {
	v, ok := raw[key]
	if !ok {
		return "", false
	}
	var s string
	if json.Unmarshal(v, &s) != nil {
		return "", false
	}
	return s, true
}

// rawObjectValue decodes an object-valued member from a raw JSON object.
func rawObjectValue(raw map[string]json.RawMessage, key string) (map[string]json.RawMessage, bool) {
	v, ok := raw[key]
	if !ok {
		return nil, false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(v, &m) != nil {
		return nil, false
	}
	return m, true
}

// jsonWithout re-encodes raw with the named keys removed.
func jsonWithout(raw map[string]json.RawMessage, keys ...string) []byte {
	out := map[string]json.RawMessage{}
	maps.Copy(out, raw)
	for _, k := range keys {
		delete(out, k)
	}
	data, _ := json.Marshal(out)
	return data
}

// chatTypedBody prepares raw for decoding into chat.Request: strips
// tool_choice and blanks non-string message contents (vision probes send
// content block arrays while chat.Request.Message.Content is a string).
func chatTypedBody(raw map[string]json.RawMessage) []byte {
	copied := maps.Clone(raw)
	delete(copied, "tool_choice")
	if msgsRaw, ok := raw["messages"]; ok {
		var msgs []map[string]json.RawMessage
		if json.Unmarshal(msgsRaw, &msgs) == nil {
			for _, msg := range msgs {
				if rawContent, ok := msg["content"]; ok {
					var s string
					if json.Unmarshal(rawContent, &s) != nil {
						msg["content"] = json.RawMessage(`""`)
					}
				}
			}
			if data, err := json.Marshal(msgs); err == nil {
				copied["messages"] = data
			}
		}
	}
	data, _ := json.Marshal(copied)
	return data
}

// probeToolChoiceIsNone reports whether the raw tool_choice asks for no tool
// call.
func probeToolChoiceIsNone(raw map[string]json.RawMessage) bool {
	if s, ok := rawStringValue(raw, "tool_choice"); ok {
		return s == "none"
	}
	if tc, ok := rawObjectValue(raw, "tool_choice"); ok {
		if typ, ok := rawStringValue(tc, "type"); ok {
			return typ == "none"
		}
	}
	return false
}

// probeChatReasoningOn reports whether the mock should include
// reasoning_content for a chat request: thinking is on by default unless
// explicitly disabled.
func probeChatReasoningOn(raw map[string]json.RawMessage) bool {
	on := true
	if s, ok := rawStringValue(raw, "reasoning_effort"); ok && s == "none" {
		on = false
	}
	if th, ok := rawObjectValue(raw, "thinking"); ok {
		if typ, ok := rawStringValue(th, "type"); ok && typ == "disabled" {
			on = false
		}
	}
	return on
}

// probeChatHistoryMissingReasoning reports whether a thinking-on tool request
// ending in a tool result omits reasoning_content on an assistant tool call.
func probeChatHistoryMissingReasoning(raw map[string]json.RawMessage) bool {
	toolsRaw, ok := raw["tools"]
	if !ok {
		return false
	}
	var tools []json.RawMessage
	if json.Unmarshal(toolsRaw, &tools) != nil || len(tools) == 0 {
		return false
	}
	explicitOn := false
	if th, ok := rawObjectValue(raw, "thinking"); ok {
		if typ, ok := rawStringValue(th, "type"); ok && typ == "enabled" {
			explicitOn = true
		}
	}
	if s, ok := rawStringValue(raw, "reasoning_effort"); ok && s != "" && s != "none" {
		explicitOn = true
	}
	if !explicitOn {
		return false
	}
	msgsRaw, ok := raw["messages"]
	if !ok {
		return false
	}
	var msgs []map[string]json.RawMessage
	if json.Unmarshal(msgsRaw, &msgs) != nil || len(msgs) == 0 {
		return false
	}
	if lastRole, _ := rawStringValue(msgs[len(msgs)-1], "role"); lastRole != "tool" {
		return false
	}
	for _, m := range msgs {
		if role, _ := rawStringValue(m, "role"); role != "assistant" {
			continue
		}
		tcsRaw, ok := m["tool_calls"]
		if !ok {
			continue
		}
		var tcs []json.RawMessage
		if json.Unmarshal(tcsRaw, &tcs) != nil || len(tcs) == 0 {
			continue
		}
		if rc, ok := rawStringValue(m, "reasoning_content"); !ok || rc == "" {
			return true
		}
	}
	return false
}

// probeCapabilityReject applies capability parameter validation for the probe
// matrix, returning the rejection message and param name when invalid.
func probeCapabilityReject(path string, raw map[string]json.RawMessage) (msg, param string) {
	if strings.HasSuffix(path, "/chat/completions") {
		return chatCapabilityReject(raw)
	}
	if strings.HasSuffix(path, "/responses") {
		return responsesCapabilityReject(raw)
	}
	if strings.HasSuffix(path, "/messages") {
		return messagesCapabilityReject(raw)
	}
	return "", ""
}

// probeResponsesMissingReasoningHistory reports whether a tool history input
// carries a function_call with its output but no reasoning item.
func probeResponsesMissingReasoningHistory(raw map[string]json.RawMessage) bool {
	rs, ok := rawObjectValue(raw, "reasoning")
	if !ok {
		return false
	}
	if effort, _ := rawStringValue(rs, "effort"); effort == "none" {
		return false
	}
	toolsRaw, ok := raw["tools"]
	if !ok {
		return false
	}
	var tools []json.RawMessage
	if json.Unmarshal(toolsRaw, &tools) != nil || len(tools) == 0 {
		return false
	}
	inputRaw, ok := raw["input"]
	if !ok {
		return false
	}
	var items []map[string]json.RawMessage
	if json.Unmarshal(inputRaw, &items) != nil {
		return false
	}
	hasCall, hasOutput, hasReasoning := false, false, false
	for _, item := range items {
		typ, _ := rawStringValue(item, "type")
		switch typ {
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

// probeMessagesMissingReasoningHistory reports whether a thinking-on tool
// history carries tool_use/tool_result blocks without a thinking block.
func probeMessagesMissingReasoningHistory(raw map[string]json.RawMessage) bool {
	th, ok := rawObjectValue(raw, "thinking")
	if !ok {
		return false
	}
	if typ, _ := rawStringValue(th, "type"); typ != "enabled" {
		return false
	}
	toolsRaw, ok := raw["tools"]
	if !ok {
		return false
	}
	var tools []json.RawMessage
	if json.Unmarshal(toolsRaw, &tools) != nil || len(tools) == 0 {
		return false
	}
	if th, ok := rawObjectValue(raw, "thinking"); ok {
		if typ, _ := rawStringValue(th, "type"); typ == "disabled" {
			return false
		}
	}
	msgsRaw, ok := raw["messages"]
	if !ok {
		return false
	}
	var msgs []map[string]json.RawMessage
	if json.Unmarshal(msgsRaw, &msgs) != nil {
		return false
	}
	hasThinking, hasToolUse, hasToolResult := false, false, false
	for _, msg := range msgs {
		blocksRaw, ok := msg["content"]
		if !ok {
			continue
		}
		var blocks []map[string]json.RawMessage
		if json.Unmarshal(blocksRaw, &blocks) != nil {
			continue
		}
		for _, block := range blocks {
			typ, _ := rawStringValue(block, "type")
			switch typ {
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

// messagesCapabilityReject validates messages capability parameters.
func messagesCapabilityReject(raw map[string]json.RawMessage) (msg, param string) {
	if th, ok := rawObjectValue(raw, "thinking"); ok {
		if typ, ok := rawStringValue(th, "type"); ok && typ != "enabled" && typ != "disabled" {
			return "thinking type invalid", "thinking"
		}
	}
	if oc, ok := rawObjectValue(raw, "output_config"); ok {
		if eff, ok := rawStringValue(oc, "effort"); ok && !probeReasoningSet[eff] {
			return "output_config.effort invalid", "output_config"
		}
	}
	if md, ok := rawObjectValue(raw, "metadata"); ok {
		if uid, ok := rawStringValue(md, "user_id"); ok && (len(uid) > 512 || !probeToolNameRe.MatchString(uid)) {
			return "metadata.user_id invalid", "metadata"
		}
	}
	if probeMessagesMissingReasoningHistory(raw) {
		return "thinking block must be passed back", "messages"
	}
	return "", ""
}

// probeResponsesReasoningOn reports whether the mock should include a
// reasoning output item: reasoning absent (provider default) or effort != none.
func probeResponsesReasoningOn(raw map[string]json.RawMessage) bool {
	rs, ok := rawObjectValue(raw, "reasoning")
	if !ok {
		return true
	}
	effort, _ := rawStringValue(rs, "effort")
	return effort != "none"
}

// responsesCapabilityReject validates responses capability parameters.
func responsesCapabilityReject(raw map[string]json.RawMessage) (msg, param string) {
	if rs, ok := rawObjectValue(raw, "reasoning"); ok {
		if effort, ok := rawStringValue(rs, "effort"); ok && !probeReasoningSet[effort] {
			return "reasoning.effort invalid", "reasoning"
		}
	}
	if text, ok := rawObjectValue(raw, "text"); ok {
		if format, ok := rawObjectValue(text, "format"); ok {
			if typ, ok := rawStringValue(format, "type"); ok && typ != "text" && typ != "json_object" && typ != "json_schema" {
				return "text.format.type invalid", "text"
			}
		}
	}
	if toolsRaw, ok := raw["tools"]; ok {
		var tools []map[string]json.RawMessage
		if json.Unmarshal(toolsRaw, &tools) == nil {
			seen := map[string]bool{}
			for _, tool := range tools {
				typ, _ := rawStringValue(tool, "type")
				name, _ := rawStringValue(tool, "name")
				switch typ {
				case "function":
					if name == "" || len(name) > 128 || !probeToolNameRe.MatchString(name) || seen[name] {
						return "tools invalid", "tools"
					}
					seen[name] = true
				case "custom":
					if name != "apply_patch" {
						return "custom tool invalid", "tools"
					}
				}
			}
		}
	}
	if u, ok := rawStringValue(raw, "user"); ok && (len(u) > 512 || !probeToolNameRe.MatchString(u)) {
		return "user invalid", "user"
	}
	if probeResponsesMissingReasoningHistory(raw) {
		return "reasoning item must be passed back", "input"
	}
	return "", ""
}

// chatCapabilityReject validates chat capability parameters.
func chatCapabilityReject(raw map[string]json.RawMessage) (msg, param string) {
	if s, ok := rawStringValue(raw, "reasoning_effort"); ok && !probeReasoningSet[s] {
		return "reasoning_effort invalid", "reasoning_effort"
	}
	if th, ok := rawObjectValue(raw, "thinking"); ok {
		if typ, ok := rawStringValue(th, "type"); ok && typ != "enabled" && typ != "disabled" {
			return "thinking type invalid", "thinking"
		}
	}
	if _, ok := raw["stream_options"]; ok {
		var on bool
		if v, ok := raw["stream"]; !ok || json.Unmarshal(v, &on) != nil || !on {
			return "stream_options should be set along with stream = true", "stream_options"
		}
	}
	if probeChatHistoryMissingReasoning(raw) {
		return "reasoning_content must be passed back", "reasoning_content"
	}
	if toolsRaw, ok := raw["tools"]; ok {
		var tools []map[string]json.RawMessage
		if json.Unmarshal(toolsRaw, &tools) == nil {
			seen := map[string]bool{}
			for _, tool := range tools {
				fn, _ := rawObjectValue(tool, "function")
				name, _ := rawStringValue(fn, "name")
				if name == "" || len(name) > 128 || !probeToolNameRe.MatchString(name) || seen[name] {
					return "tools invalid", "tools"
				}
				seen[name] = true
			}
		}
	}
	if rf, ok := rawObjectValue(raw, "response_format"); ok {
		if typ, ok := rawStringValue(rf, "type"); ok && typ != "text" && typ != "json_object" {
			return "response_format invalid", "response_format"
		}
	}
	if uid, ok := rawStringValue(raw, "user_id"); ok && (len(uid) > 512 || !probeToolNameRe.MatchString(uid)) {
		return "user_id invalid", "user_id"
	}
	return "", ""
}

// visionStats summarizes image blocks found in a request body for the test
// mock.
type visionStats struct {
	Images        int
	Corrupt       bool
	InvalidDetail bool
	BadRole       bool
	MissingSource bool
	TwoSources    bool
}

// probeVisionDataURLValid reports whether u is a base64 data URL with a valid
// payload.
func probeVisionDataURLValid(u string) bool {
	_, payload, ok := strings.Cut(u, ";base64,")
	if !ok {
		return false
	}
	_, err := base64.StdEncoding.DecodeString(payload)
	return err == nil
}

// probeVisionStatsFromBody walks messages/input content blocks and records
// image count and validation flags.
func probeVisionStatsFromBody(raw map[string]json.RawMessage) visionStats {
	var st visionStats
	bodyBytes, err := json.Marshal(raw)
	if err != nil {
		return st
	}
	var body map[string]any
	if json.Unmarshal(bodyBytes, &body) != nil {
		return st
	}
	for _, key := range []string{"messages", "input"} {
		items, ok := body[key].([]any)
		if !ok {
			continue
		}
		for _, rawItem := range items {
			item, ok := rawItem.(map[string]any)
			if !ok {
				continue
			}
			role, _ := item["role"].(string)
			blocks, ok := item["content"].([]any)
			if !ok {
				continue
			}
			for _, rawBlock := range blocks {
				block, ok := rawBlock.(map[string]any)
				if !ok {
					continue
				}
				isImage := false
				switch block["type"] {
				case "image_url":
					img, _ := block["image_url"].(map[string]any)
					u, _ := img["url"].(string)
					if !probeVisionDataURLValid(u) {
						st.Corrupt = true
					}
					if d, _ := img["detail"].(string); d != "" {
						switch d {
						case "low", "high", "original", "auto":
						default:
							st.InvalidDetail = true
						}
					}
					isImage = true
				case "input_image":
					u, hasURL := block["image_url"].(string)
					_, hasFile := block["file_id"].(string)
					if !hasURL && !hasFile {
						st.MissingSource = true
					}
					if hasURL && hasFile {
						st.TwoSources = true
					}
					if hasURL && !probeVisionDataURLValid(u) {
						st.Corrupt = true
					}
					if d, _ := block["detail"].(string); d != "" {
						switch d {
						case "low", "high", "original", "auto":
						default:
							st.InvalidDetail = true
						}
					}
					isImage = true
				case "file":
					u, _ := block["file_data"].(string)
					if !strings.HasPrefix(u, "data:image/") || !probeVisionDataURLValid(u) {
						st.Corrupt = true
					}
					isImage = true
				case "image":
					src, _ := block["source"].(map[string]any)
					if stype, _ := src["type"].(string); stype == "base64" {
						data, _ := src["data"].(string)
						if _, err := base64.StdEncoding.DecodeString(data); err != nil {
							st.Corrupt = true
						}
						isImage = true
					}
				}
				if isImage {
					if role == "system" || role == "assistant" {
						st.BadRole = true
					}
					st.Images++
				}
			}
		}
	}
	return st
}

// probeVisionReject applies image validation rules for the probe matrix.
func probeVisionReject(_ string, raw map[string]json.RawMessage) (msg, param string) {
	st := probeVisionStatsFromBody(raw)
	switch {
	case st.Corrupt:
		return "invalid image data", "image_url"
	case st.InvalidDetail:
		return "invalid image detail", "detail"
	case st.BadRole:
		return "image not allowed in role", "messages"
	case st.MissingSource:
		return "input_image missing source", "input"
	case st.TwoSources:
		return "input_image has two sources", "input"
	}
	return "", ""
}

// lineHas reports whether a report line containing id also contains mark
// (report lines pad the case ID, so substring checks across the padding are
// fragile).
func lineHas(out, id, mark string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, id) && strings.Contains(line, mark) {
			return true
		}
	}
	return false
}

// sse writes an SSE event.
func sse(w http.ResponseWriter, payload string) {
	io.WriteString(w, "data: "+payload+"\n\n")
}

// allCaseIDs are the compatibility tests across all three formats.
var allCaseIDs = []string{
	"chat:basic", "chat:system-message", "chat:multiturn", "chat:response_format", "chat:seed", "chat:tool-call", "chat:multi-tool", "chat:thinking-tool-call", "chat:stream-usage", "chat:truncation",
	"chat:auth-invalid", "chat:auth-missing", "chat:missing-model", "chat:missing-required", "chat:invalid-param", "chat:missing-tool-output", "chat:orphan-tool-output",
	"responses:basic", "responses:instructions", "responses:multiturn", "responses:reasoning", "responses:text.format",
	"responses:text.verbosity", "responses:prompt_cache_key", "responses:tool-call", "responses:multi-tool", "responses:thinking-tool-call", "responses:stream-usage", "responses:truncation",
	"responses:auth-invalid", "responses:auth-missing", "responses:missing-model", "responses:missing-required", "responses:invalid-param", "responses:missing-tool-output", "responses:orphan-tool-output",
	"messages:basic", "messages:system", "messages:multiturn", "messages:thinking", "messages:cache_control", "messages:tool-use", "messages:multi-tool", "messages:thinking-tool-use", "messages:stream-usage", "messages:truncation",
	"messages:auth-invalid", "messages:auth-missing", "messages:missing-model", "messages:missing-required", "messages:invalid-param", "messages:missing-tool-output", "messages:orphan-tool-output",
}

var (
	computeRe         = regexp.MustCompile(`Compute (\d+) plus (\d+)`)
	reasoningSampleRe = regexp.MustCompile(`Reasoning sample (\d+)\.`)
)

// scenarioAnswer returns the deterministic answer for a scenario prompt, or
// "" when the prompt is not a scenario prompt.
func scenarioAnswer(prompt string) string {
	if m := computeRe.FindStringSubmatch(prompt); m != nil {
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		return strconv.Itoa(a + b)
	}
	if m := reasoningSampleRe.FindStringSubmatch(prompt); m != nil {
		n, _ := strconv.Atoi(m[1])
		sumMultiples := func(d, max int) int {
			k := max / d
			return d * k * (k + 1) / 2
		}
		a := sumMultiples(3, 300+30*n)
		b := sumMultiples(7, 200+30*n)
		c := 40 + n
		return strconv.Itoa((a-b)*2 + c*c)
	}
	if strings.Contains(prompt, "JSON array of every integer from 1 through 100") {
		ints := make([]int, 100)
		for i := range ints {
			ints[i] = i + 1
		}
		b, _ := json.Marshal(ints)
		return string(b)
	}
	return ""
}

// apiMockHandler serves passable responses for all three formats, switching
// between SSE and JSON on the request's Stream flag.
func apiMockHandler(t *testing.T) http.HandlerFunc {
	// payload holds the SSE events and the non-streaming JSON reply.
	type payload struct {
		events []string
		json   string
	}

	probeCounts := map[string]bool{}
	probeCached := func(prompt string) (cached, write int, ok bool) {
		if !strings.Contains(prompt, "Return exactly CACHE_OK.") {
			return 0, 0, false
		}
		prefix := strings.SplitN(prompt, "\n", 2)[0]
		if probeCounts[prefix] {
			return 1000, 0, true
		}
		probeCounts[prefix] = true
		return 0, 500, true
	}
	promptText := func(content any) string {
		if s, ok := content.(string); ok {
			return s
		}
		if blocks, ok := content.([]any); ok {
			for _, b := range blocks {
				if bm, ok := b.(map[string]any); ok {
					if t, ok := bm["text"].(string); ok {
						return t
					}
				}
			}
		}
		return ""
	}

	chatText := func(text string, reasoning bool) payload {
		ev, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text}}}})
		msg := map[string]any{"content": text}
		if reasoning {
			msg["reasoning_content"] = "thinking"
		}
		js, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": msg, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
		return payload{
			events: []string{string(ev), `{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, "[DONE]"},
			json:   string(js),
		}
	}
	responsesText := func(text string) payload {
		ev, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text})
		js, _ := json.Marshal(map[string]any{
			"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": text}}}},
			"status": "completed",
			"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
		return payload{
			events: []string{string(ev), `{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":5}}}`, "[DONE]"},
			json:   string(js),
		}
	}
	messagesText := func(text string) payload {
		delta, _ := json.Marshal(map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": text}})
		js, _ := json.Marshal(map[string]any{
			"content":     []any{map[string]any{"type": "text", "text": text}},
			"stop_reason": "end_turn",
			"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
		return payload{
			events: []string{
				`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
				`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
				string(delta),
				`{"type":"content_block_stop"}`,
				`{"type":"message_delta","usage":{"input_tokens":10,"output_tokens":5}}`,
				`{"type":"message_stop"}`,
			},
			json: string(js),
		}
	}

	chatCacheTurns := 0
	chatPayload := func(req *chat.Request, raw map[string]json.RawMessage) payload {
		if len(req.Messages) > 0 {
			if cached, _, ok := probeCached(req.Messages[0].Content); ok {
				ev, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "CACHE_OK"}}}})
				usage, _ := json.Marshal(map[string]any{
					"prompt_tokens": 2000 + cached, "completion_tokens": 5,
					"prompt_tokens_details": map[string]any{"cached_tokens": cached},
				})
				return payload{
					events: []string{string(ev), `{"choices":[],"usage":` + string(usage) + `}`, "[DONE]"},
					json:   `{"choices":[{"message":{"content":"CACHE_OK"}}],"usage":` + string(usage) + `}`,
				}
			}
		}
		if len(req.Messages) > 0 {
			if req.Messages[len(req.Messages)-1].Content == cases.JSONEscapePrompt {
				return chatText(cases.JSONEscapeExpected, probeChatReasoningOn(raw))
			}
		}
		if len(req.Messages) > 0 {
			if ans := scenarioAnswer(req.Messages[0].Content); ans != "" {
				return chatText(ans, false)
			}
		}
		if len(req.Messages) > 0 {
			switch req.Messages[len(req.Messages)-1].Content {
			case cases.MultiturnRememberPrompt:
				return chatText(cases.MultiturnAssistantReply, probeChatReasoningOn(raw))
			case cases.MultiturnRecallPrompt:
				return chatText(cases.MultiturnAnswer, probeChatReasoningOn(raw))
			case cases.TruncationPrompt:
				return payload{
					events: []string{
						`{"choices":[{"delta":{"content":"1 2 3"}}]}`,
						`{"choices":[{"delta":{},"finish_reason":"length"}]}`,
						`{"usage":{"prompt_tokens":10,"completion_tokens":32,"total_tokens":42}}`,
						"[DONE]",
					},
					json: `{"choices":[{"message":{"content":"1 2 3"},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":32,"total_tokens":42}}`,
				}
			}
		}
		if len(req.Messages) > 0 && req.Messages[0].Content == cases.MultiToolPrompt {
			for _, m := range req.Messages {
				if m.Role == "tool" {
					return chatText(cases.MultiToolReceiptShanghai+" "+cases.MultiToolReceiptBeijing, probeChatReasoningOn(raw))
				}
			}
			call1 := map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"location":"Shanghai"}`}}
			call2 := map[string]any{"id": "c2", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"location":"Beijing"}`}}
			delta1, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
				"tool_calls": []any{map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"location":"Shanghai"}`}}},
			}}}})
			delta2, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
				"tool_calls": []any{map[string]any{"index": 1, "id": "c2", "type": "function", "function": map[string]any{"name": "get_weather", "arguments": `{"location":"Beijing"}`}}},
			}}}})
			jsonOut, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{"tool_calls": []any{call1, call2}}, "finish_reason": "tool_calls"}},
				"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
			})
			return payload{
				events: []string{
					string(delta1), string(delta2),
					`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
					`{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
					"[DONE]",
				},
				json: string(jsonOut),
			}
		}
		if st := probeVisionStatsFromBody(raw); st.Images > 0 {
			return chatText(fmt.Sprintf(`{"red_squares": %d}`, 3*st.Images), false)
		}
		switch {
		case len(req.Tools) > 0 && len(req.Messages) > 0 && req.Messages[0].Role == "system":
			// cache session: system message + tools + growing history
			chatCacheTurns++
			if chatCacheTurns == 1 {
				return payload{json: `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5000,"completion_tokens":20}}`}
			}
			return payload{json: `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":5030,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":4970}}}`}
		case len(req.Tools) > 0:
			for _, m := range req.Messages {
				if m.Role == "tool" {
					return payload{
						events: []string{
							`{"choices":[{"delta":{"content":"RCPT_91"}}]}`,
							`{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
							"[DONE]",
						},
						json: `{"choices":[{"message":{"content":"RCPT_91"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
					}
				}
			}
			if probeToolChoiceIsNone(raw) {
				return chatText("pong", probeChatReasoningOn(raw))
			}
			toolName, args := "record", `{"code":"probe","count":1,"ok":true}`
			if len(req.Tools) > 0 && req.Tools[0].Function.Name != "" {
				toolName = req.Tools[0].Function.Name
			}
			if toolName == "get_weather" {
				args = `{"location":"Shanghai"}`
			}
			toolCall := map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": toolName, "arguments": args}}
			reasoningOn := probeChatReasoningOn(raw)
			msg := map[string]any{"tool_calls": []any{toolCall}}
			if reasoningOn {
				msg["reasoning_content"] = "thinking"
			}
			jsonOut, _ := json.Marshal(map[string]any{
				"choices": []any{map[string]any{"message": msg, "finish_reason": "tool_calls"}},
				"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
			})
			delta, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
				"tool_calls": []any{map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": toolName, "arguments": args}}},
			}}}})
			events := []string{}
			if reasoningOn {
				events = append(events, `{"choices":[{"delta":{"reasoning_content":"thinking"}}]}`)
			}
			events = append(events,
				string(delta),
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
				`{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
				"[DONE]",
			)
			return payload{
				events: events,
				json:   string(jsonOut),
			}
		case req.ResponseFormat != nil:
			return chatText(`{"name":"Alice"}`, probeChatReasoningOn(raw))
		case len(req.Messages) > 0 && req.Messages[0].Role == "system":
			return chatText("hello", probeChatReasoningOn(raw))
		default:
			return chatText("pong", probeChatReasoningOn(raw))
		}
	}
	responsesCacheTurns := 0
	responsesPayload := func(req *responses.Request, raw map[string]json.RawMessage) payload {
		textPayload := func(text string) payload {
			output := []any{}
			if probeResponsesReasoningOn(raw) {
				output = append(output, map[string]any{
					"type":    "reasoning",
					"content": []any{map[string]any{"type": "reasoning_text", "text": "thinking"}},
				})
			}
			output = append(output, map[string]any{
				"type":    "message",
				"content": []any{map[string]any{"type": "output_text", "text": text}},
			})
			ev, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": text})
			js, _ := json.Marshal(map[string]any{
				"output": output,
				"status": "completed",
				"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
			})
			return payload{
				events: []string{string(ev), `{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":5}}}`, "[DONE]"},
				json:   string(js),
			}
		}
		if s, ok := req.Input.(string); ok {
			if cached, _, ok := probeCached(s); ok {
				ev, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": "CACHE_OK"})
				usage := map[string]any{"input_tokens": 2000 + cached, "output_tokens": 5,
					"input_tokens_details": map[string]any{"cached_tokens": cached}}
				comp, _ := json.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{
					"status": "completed", "usage": usage,
				}})
				js, _ := json.Marshal(map[string]any{
					"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": "CACHE_OK"}}}},
					"status": "completed", "usage": usage,
				})
				return payload{events: []string{string(ev), string(comp), "[DONE]"}, json: string(js)}
			}
		}
		if s, ok := req.Input.(string); ok {
			if s == cases.JSONEscapePrompt {
				return responsesText(cases.JSONEscapeExpected)
			}
			if ans := scenarioAnswer(s); ans != "" {
				return responsesText(ans)
			}
			if s == cases.MultiturnRememberPrompt {
				return responsesText(cases.MultiturnAssistantReply)
			}
			if s == cases.TruncationPrompt {
				return payload{
					events: []string{
						`{"type":"response.output_text.delta","delta":"1 2 3"}`,
						`{"type":"response.incomplete","response":{"status":"incomplete","usage":{"input_tokens":10,"output_tokens":32}}}`,
					},
					json: `{"output":[{"type":"message","content":[{"type":"output_text","text":"1 2 3"}]}],"status":"incomplete","usage":{"input_tokens":10,"output_tokens":32}}`,
				}
			}
		}
		if items, ok := req.Input.([]any); ok && len(items) > 0 {
			if last, ok := items[len(items)-1].(map[string]any); ok && last["content"] == cases.MultiturnRecallPrompt {
				return responsesText(cases.MultiturnAnswer)
			}
		}
		if st := probeVisionStatsFromBody(raw); st.Images > 0 {
			return textPayload(fmt.Sprintf(`{"red_squares": %d}`, 3*st.Images))
		}
		if s, ok := req.Input.(string); ok && s == cases.MultiToolPrompt && len(req.Tools) > 0 {
			fn1 := map[string]any{"type": "function_call", "id": "fc_m1", "call_id": "call_m1", "name": "get_weather", "arguments": `{"location":"Shanghai"}`}
			fn2 := map[string]any{"type": "function_call", "id": "fc_m2", "call_id": "call_m2", "name": "get_weather", "arguments": `{"location":"Beijing"}`}
			ev1, _ := json.Marshal(map[string]any{"type": "response.output_item.done", "item": fn1})
			ev2, _ := json.Marshal(map[string]any{"type": "response.output_item.done", "item": fn2})
			js, _ := json.Marshal(map[string]any{
				"output": []any{fn1, fn2},
				"status": "completed",
				"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
			})
			return payload{
				events: []string{
					string(ev1), string(ev2),
					`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
					"[DONE]",
				},
				json: string(js),
			}
		}
		switch {
		case req.Instructions != nil && len(req.Tools) > 0:
			responsesCacheTurns++
			if responsesCacheTurns == 1 {
				return payload{json: `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5000,"output_tokens":20}}`}
			}
			return payload{json: `{"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}],"status":"completed","usage":{"input_tokens":5030,"output_tokens":20,"input_tokens_details":{"cached_tokens":4970}}}`}
		case len(req.Tools) > 0:
			closure := false
			multiTool := false
			if items, ok := req.Input.([]any); ok {
				for _, it := range items {
					m, ok := it.(map[string]any)
					if !ok {
						continue
					}
					if m["type"] == "function_call_output" {
						closure = true
					}
					if m["content"] == cases.MultiToolPrompt {
						multiTool = true
					}
				}
			}
			if closure {
				answer := cases.ToolReceipt
				if multiTool {
					answer = cases.MultiToolReceiptShanghai + " " + cases.MultiToolReceiptBeijing
				}
				ev, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": answer})
				js, _ := json.Marshal(map[string]any{
					"output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": answer}}}},
					"status": "completed",
					"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
				})
				return payload{
					events: []string{
						string(ev),
						`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
						"[DONE]",
					},
					json: string(js),
				}
			}
			if probeToolChoiceIsNone(raw) {
				return textPayload("pong")
			}
			toolName := ""
			for _, tool := range req.Tools {
				if tool.Type == "function" {
					toolName = tool.Name
					break
				}
			}
			if toolName == "" {
				return textPayload("pong")
			}
			args := `{"code":"probe","count":1,"ok":true}`
			if toolName == "get_weather" {
				args = `{"location":"Shanghai"}`
			}
			fnItem := map[string]any{
				"type": "function_call", "id": "fc_1", "call_id": "call_1",
				"name": toolName, "arguments": args,
			}
			output := []any{}
			events := []string{}
			if probeResponsesReasoningOn(raw) {
				reasonItem := map[string]any{
					"type":    "reasoning",
					"content": []any{map[string]any{"type": "reasoning_text", "text": "thinking"}},
				}
				output = append(output, reasonItem)
				reasonEv, _ := json.Marshal(map[string]any{"type": "response.output_item.done", "item": reasonItem})
				events = append(events, string(reasonEv))
			}
			output = append(output, fnItem)
			doneEv, _ := json.Marshal(map[string]any{"type": "response.output_item.done", "item": fnItem})
			events = append(events,
				string(doneEv),
				`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}}`,
				"[DONE]",
			)
			js, _ := json.Marshal(map[string]any{
				"output": output,
				"status": "completed",
				"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5},
			})
			return payload{
				events: events,
				json:   string(js),
			}
		case req.Instructions != nil:
			return textPayload("hello")
		case req.Text != nil && req.Text.Format != nil:
			return textPayload(`{"name":"Alice"}`)
		default:
			return textPayload("pong")
		}
	}
	msgCacheTurns := 0
	messagesPayload := func(req *messages.Request, raw map[string]json.RawMessage) payload {
		thinkingOn := true
		if th, ok := rawObjectValue(raw, "thinking"); ok {
			if typ, _ := rawStringValue(th, "type"); typ == "disabled" {
				thinkingOn = false
			}
		}
		toolChoiceType := func() string {
			if s, ok := rawStringValue(raw, "tool_choice"); ok {
				return s
			}
			if tc, ok := rawObjectValue(raw, "tool_choice"); ok {
				typ, _ := rawStringValue(tc, "type")
				return typ
			}
			return ""
		}
		textPayload := func(text string) payload {
			content := []any{}
			if thinkingOn {
				content = append(content, map[string]any{"type": "thinking", "thinking": "thinking"})
			}
			content = append(content, map[string]any{"type": "text", "text": text})
			delta, _ := json.Marshal(map[string]any{"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": text}})
			js, _ := json.Marshal(map[string]any{
				"content":     content,
				"stop_reason": "end_turn",
				"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
			})
			return payload{
				events: []string{
					`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
					string(delta),
					`{"type":"content_block_stop"}`,
					`{"type":"message_delta","usage":{"input_tokens":10,"output_tokens":5}}`,
					`{"type":"message_stop"}`,
				},
				json: string(js),
			}
		}
		if len(req.Messages) > 0 {
			if s := promptText(req.Messages[0].Content); s != "" {
				if cached, write, ok := probeCached(s); ok {
					usage := map[string]any{"input_tokens": 1000, "cache_creation_input_tokens": write, "cache_read_input_tokens": cached}
					start, _ := json.Marshal(map[string]any{"type": "message_start", "message": map[string]any{"usage": usage}})
					delta, _ := json.Marshal(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "CACHE_OK"}})
					done, _ := json.Marshal(map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}, "usage": map[string]any{"output_tokens": 5}})
					js, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": "CACHE_OK"}},
						"stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 1000, "output_tokens": 5,
							"cache_creation_input_tokens": write, "cache_read_input_tokens": cached}})
					return payload{events: []string{
						string(start),
						`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
						string(delta),
						`{"type":"content_block_stop"}`,
						string(done),
						`{"type":"message_stop"}`,
					}, json: string(js)}
				}
			}
		}
		if len(req.Messages) > 0 {
			if s, ok := req.Messages[0].Content.(string); ok {
				if ans := scenarioAnswer(s); ans != "" {
					return messagesText(ans)
				}
			}
		}
		if len(req.Messages) > 0 {
			if s, ok := req.Messages[len(req.Messages)-1].Content.(string); ok {
				switch s {
				case cases.MultiturnRememberPrompt:
					return textPayload(cases.MultiturnAssistantReply)
				case cases.MultiturnRecallPrompt:
					return textPayload(cases.MultiturnAnswer)
				case cases.TruncationPrompt:
					return payload{
						events: []string{
							`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
							`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
							`{"type":"content_block_delta","delta":{"type":"text_delta","text":"1 2 3"}}`,
							`{"type":"content_block_stop"}`,
							`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"input_tokens":10,"output_tokens":32}}`,
							`{"type":"message_stop"}`,
						},
						json: `{"content":[{"type":"text","text":"1 2 3"}],"stop_reason":"max_tokens","usage":{"input_tokens":10,"output_tokens":32}}`,
					}
				}
			}
		}
		if st := probeVisionStatsFromBody(raw); st.Images > 0 {
			return textPayload(fmt.Sprintf(`{"red_squares": %d}`, 3*st.Images))
		}
		if len(req.Messages) > 0 {
			if s, ok := req.Messages[0].Content.(string); ok && s == cases.MultiToolPrompt {
				hasToolResult := false
				for _, m := range req.Messages {
					if blocks, ok := m.Content.([]any); ok {
						for _, b := range blocks {
							if bm, ok := b.(map[string]any); ok && bm["type"] == "tool_result" {
								hasToolResult = true
							}
						}
					}
				}
				if hasToolResult {
					return textPayload(cases.MultiToolReceiptShanghai + " " + cases.MultiToolReceiptBeijing)
				}
				input1, _ := json.Marshal(map[string]any{"location": "Shanghai"})
				input2, _ := json.Marshal(map[string]any{"location": "Beijing"})
				start1, _ := json.Marshal(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "tool_use", "id": "tu1", "name": "get_weather", "input": map[string]any{}}})
				delta1, _ := json.Marshal(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(input1)}})
				start2, _ := json.Marshal(map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "tool_use", "id": "tu2", "name": "get_weather", "input": map[string]any{}}})
				delta2, _ := json.Marshal(map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(input2)}})
				js, _ := json.Marshal(map[string]any{
					"content": []any{
						map[string]any{"type": "tool_use", "id": "tu1", "name": "get_weather", "input": map[string]any{"location": "Shanghai"}},
						map[string]any{"type": "tool_use", "id": "tu2", "name": "get_weather", "input": map[string]any{"location": "Beijing"}},
					},
					"stop_reason": "tool_use",
					"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
				})
				return payload{
					events: []string{
						`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
						string(start1), string(delta1), `{"type":"content_block_stop","index":0}`,
						string(start2), string(delta2), `{"type":"content_block_stop","index":1}`,
						`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
						`{"type":"message_stop"}`,
					},
					json: string(js),
				}
			}
		}
		switch {
		case len(req.System) > 0 && len(req.Tools) > 0:
			// cache session: system block + tools + growing history
			msgCacheTurns++
			if msgCacheTurns == 1 {
				return payload{json: `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":5000,"output_tokens":20,"cache_creation_input_tokens":5000}}`}
			}
			return payload{json: `{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":5030,"output_tokens":20,"cache_read_input_tokens":4970}}`}
		case len(req.Tools) > 0:
			for _, m := range req.Messages {
				if blocks, ok := m.Content.([]any); ok {
					for _, b := range blocks {
						if bm, ok := b.(map[string]any); ok && bm["type"] == "tool_result" {
							return payload{
								events: []string{
									`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
									`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
									`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"RCPT_91"}}`,
									`{"type":"content_block_stop","index":0}`,
									`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
									`{"type":"message_stop"}`,
								},
								json: `{"content":[{"type":"text","text":"RCPT_91"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`,
							}
						}
					}
				}
			}
			if toolChoiceType() == "none" {
				return textPayload("pong")
			}
			toolName := "record"
			if len(req.Tools) > 0 && req.Tools[0].Name != "" {
				toolName = req.Tools[0].Name
			}
			input := map[string]any{"code": "probe", "count": 1, "ok": true}
			if toolName == "get_weather" {
				input = map[string]any{"location": "Shanghai"}
			}
			inputJSON, _ := json.Marshal(input)
			toolIndex := 0
			events := []string{`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}`}
			content := []any{}
			if thinkingOn {
				events = append(events,
					`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"thinking"}}`,
					`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig1"}}`,
					`{"type":"content_block_stop","index":0}`,
				)
				content = append(content, map[string]any{"type": "thinking", "thinking": "thinking", "signature": "sig1"})
				toolIndex = 1
			}
			startEv, _ := json.Marshal(map[string]any{
				"type": "content_block_start", "index": toolIndex,
				"content_block": map[string]any{"type": "tool_use", "id": "tu1", "name": toolName, "input": map[string]any{}},
			})
			deltaEv, _ := json.Marshal(map[string]any{
				"type": "content_block_delta", "index": toolIndex,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": string(inputJSON)},
			})
			content = append(content, map[string]any{
				"type": "tool_use", "id": "tu1", "name": toolName, "input": input,
			})
			events = append(events,
				string(startEv),
				string(deltaEv),
				fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, toolIndex),
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
				`{"type":"message_stop"}`,
			)
			js, _ := json.Marshal(map[string]any{
				"content":     content,
				"stop_reason": "tool_use",
				"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
			})
			return payload{
				events: events,
				json:   string(js),
			}
		case len(req.System) > 0:
			return textPayload("hello")
		default:
			return textPayload("pong")
		}
	}

	serve := func(w http.ResponseWriter, stream bool, p payload) {
		// Keep every exchange above one millisecond so timing evidence is
		// non-zero in the JSON report.
		time.Sleep(time.Millisecond)
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, ev := range p.events {
				sse(w, ev)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, p.json)
	}

	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request: %v", err)
		}
		reject := func(status int, typ, param, msg string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
				"message": msg, "type": typ, "param": param, "code": "invalid_api_key",
			}})
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"), strings.HasSuffix(r.URL.Path, "/responses"):
			if auth := r.Header.Get("Authorization"); auth != "Bearer test-key" {
				reject(http.StatusUnauthorized, "authentication_error", "", "invalid api key")
				return
			}
		case strings.HasSuffix(r.URL.Path, "/messages"):
			if key := r.Header.Get("x-api-key"); key != "test-key" {
				reject(http.StatusUnauthorized, "authentication_error", "", "invalid api key")
				return
			}
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(body, &raw); err != nil {
			reject(http.StatusBadRequest, "invalid_request_error", "", "invalid json")
			return
		}
		if _, ok := raw["model"]; !ok {
			reject(http.StatusBadRequest, "invalid_request_error", "model", "model is required")
			return
		}
		if msg, param := probeStreamReject(raw); param != "" {
			reject(http.StatusBadRequest, "invalid_request_error", param, msg)
			return
		}
		if msg, param := probeRangeReject(r.URL.Path, raw); param != "" {
			reject(http.StatusBadRequest, "invalid_request_error", param, msg)
			return
		}
		if msg, param := probeCapabilityReject(r.URL.Path, raw); param != "" {
			reject(http.StatusBadRequest, "invalid_request_error", param, msg)
			return
		}
		if msg, param := probeVisionReject(r.URL.Path, raw); param != "" {
			reject(http.StatusBadRequest, "invalid_request_error", param, msg)
			return
		}
		if msg, param := toolPairingReject(r.URL.Path, raw); param != "" {
			reject(http.StatusBadRequest, "invalid_request_error", param, msg)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			if lpRaw, ok := raw["logprobs"]; ok {
				var logprobs bool
				if json.Unmarshal(lpRaw, &logprobs) == nil && logprobs {
					serve(w, false, payload{json: `{"choices":[{"message":{"content":"pong"},"logprobs":{"content":[{"token":"pong"}]},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`})
					return
				}
			}
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var req chat.Request
			if err := json.Unmarshal(chatTypedBody(raw), &req); err != nil {
				t.Fatalf("decode chat request: %v", err)
			}
			if len(req.Messages) == 0 {
				reject(http.StatusBadRequest, "invalid_request_error", "messages", "messages is required")
				return
			}
			if req.MaxCompletionTokens != nil && *req.MaxCompletionTokens < 0 {
				reject(http.StatusBadRequest, "invalid_request_error", "max_completion_tokens", "must be positive")
				return
			}
			serve(w, req.Stream, chatPayload(&req, raw))
		case strings.HasSuffix(r.URL.Path, "/responses"):
			var req responses.Request
			if err := json.Unmarshal(jsonWithout(raw, "tool_choice"), &req); err != nil {
				t.Fatalf("decode responses request: %v", err)
			}
			if _, ok := raw["input"]; !ok && req.Instructions == nil {
				reject(http.StatusBadRequest, "invalid_request_error", "input", "input is required")
				return
			}
			if req.MaxOutputTokens != nil && *req.MaxOutputTokens < 0 {
				reject(http.StatusBadRequest, "invalid_request_error", "max_output_tokens", "must be positive")
				return
			}
			serve(w, req.Stream, responsesPayload(&req, raw))
		case strings.HasSuffix(r.URL.Path, "/messages"):
			var req messages.Request
			if err := json.Unmarshal(body, &req); err != nil {
				t.Fatalf("decode messages request: %v", err)
			}
			if len(req.Messages) == 0 {
				reject(http.StatusBadRequest, "invalid_request_error", "messages", "messages is required")
				return
			}
			if req.MaxTokens < 0 {
				reject(http.StatusBadRequest, "invalid_request_error", "max_tokens", "must be positive")
				return
			}
			serve(w, req.Stream, messagesPayload(&req, raw))
		}
	}
}

func TestCompatibilityAllPass(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "compatibility")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, id := range allCaseIDs {
		if !lineHas(out, id, "PASS") {
			t.Errorf("output missing %q PASS\noutput:\n%s", id, out)
		}
	}
}

// The --no-stream mode runs the same 53 cases against plain JSON responses.
func TestCompatibilityNoStreamAllPass(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "--no-stream", "compatibility")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, id := range allCaseIDs {
		if !lineHas(out, id, "PASS") {
			t.Errorf("output missing %q PASS\noutput:\n%s", id, out)
		}
	}
}

func TestCompatibilityFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"nope"}`)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "compatibility")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !lineHas(out, "chat:basic", "FAIL") {
		t.Errorf("output missing basic failure\noutput:\n%s", out)
	}
	if !lineHas(out, "chat:seed", "NOT_RUN") {
		t.Errorf("output missing NOT_RUN for skipped case\noutput:\n%s", out)
	}
	if !strings.Contains(out, "skipped: basic failed") {
		t.Errorf("output missing skip note\noutput:\n%s", out)
	}
}

// A transport failure (no HTTP response) makes the basic case INCONCLUSIVE
// and gates the rest to NOT_RUN; the run still exits 1.
func TestCompatibilityTransportFailureInconclusive(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()
	cfg := writeConfig(t, t.TempDir(), url)
	outPath := filepath.Join(t.TempDir(), "report.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "compatibility")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !lineHas(out, "chat:basic", "INCONCLUSIVE") {
		t.Errorf("output missing INCONCLUSIVE basic\noutput:\n%s", out)
	}
	if !lineHas(out, "chat:seed", "NOT_RUN") {
		t.Errorf("output missing NOT_RUN skipped case\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CompatJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v", err)
	}
	for _, r := range reports {
		if r.Support {
			t.Errorf("report %s support = true, want false", r.APIFormat)
		}
		if len(r.Cases) == 0 || r.Cases[0].Verdict != "INCONCLUSIVE" {
			t.Errorf("report %s first case = %+v, want INCONCLUSIVE basic", r.APIFormat, r.Cases)
		}
		for _, c := range r.Cases[1:] {
			if c.Verdict != "NOT_RUN" || c.Detail != "skipped: basic failed" {
				t.Errorf("report %s case %s = %+v, want NOT_RUN skipped", r.APIFormat, c.ID, c)
			}
		}
	}
}

func TestCompatibilityTestSelection(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "compatibility", "chat:seed")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if strings.Contains(out, "chat:basic") {
		t.Errorf("output includes chat:basic, want only chat:seed\noutput:\n%s", out)
	}
	if !lineHas(out, "chat:seed", "PASS") {
		t.Errorf("output missing chat:seed\noutput:\n%s", out)
	}

	code, out = runRoot(t, "--config", cfg, "compatibility", "nope")
	if code != 2 {
		t.Errorf("exit code = %d for unknown test, want 2", code)
	}
	if !strings.Contains(out, "test not found: nope") {
		t.Errorf("output missing 'test not found'\noutput:\n%s", out)
	}
}

func TestUnknownAPIGFormat(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	code, out := runRoot(t, "--config", cfg, "--api-format", "bogus", "compatibility")
	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(out, "unknown --api-format") {
		t.Errorf("output missing 'unknown --api-format'\noutput:\n%s", out)
	}
}

func TestList(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	code, out := runRoot(t, "--config", cfg, "list")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	for _, id := range []string{"chat:seed", "responses:reasoning", "messages:thinking"} {
		if !strings.Contains(out, id) {
			t.Errorf("list missing %q\noutput:\n%s", id, out)
		}
	}
}

// The version subcommand and the cobra --version flag both report the
// build-time version: ldflags-injected values in release binaries, "dev" for a
// plain go build.
func TestVersion(t *testing.T) {
	code, out := runRoot(t, "version")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, version) || !strings.Contains(out, commit) {
		t.Errorf("output missing version %q / commit %q\noutput:\n%s", version, commit, out)
	}

	code, out = runRoot(t, "--version")
	if code != 0 {
		t.Fatalf("--version exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, version) {
		t.Errorf("--version output missing %q\noutput:\n%s", version, out)
	}
}

func TestLatencyRun(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "latency", "--iterations", "2", "--concurrency", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "4 requests") {
		t.Errorf("output missing request count\noutput:\n%s", out)
	}
	if !strings.Contains(out, "TTFB:") || !strings.Contains(out, "TTFT:") {
		t.Errorf("streamed latency benchmark should report TTFB/TTFT\noutput:\n%s", out)
	}
	if !strings.Contains(out, "RPS:") {
		t.Errorf("output missing RPS\noutput:\n%s", out)
	}
}

func TestLatencyNoStream(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "--no-stream", "latency", "--iterations", "2", "--concurrency", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if strings.Contains(out, "TTFB:") || strings.Contains(out, "TTFT:") {
		t.Errorf("non-streamed latency benchmark must omit TTFB/TTFT\noutput:\n%s", out)
	}
}

func TestThroughputRun(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "throughput", "--iterations", "2", "--concurrency", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "4 requests") {
		t.Errorf("output missing request count\noutput:\n%s", out)
	}
	if !strings.Contains(out, "TPOT:") || !strings.Contains(out, "TPS:") {
		t.Errorf("throughput benchmark should report TPOT/TPS\noutput:\n%s", out)
	}
	if !strings.Contains(out, "Tokens:") {
		t.Errorf("output missing token stats\noutput:\n%s", out)
	}
	if !strings.Contains(out, "RPS:") {
		t.Errorf("output missing RPS\noutput:\n%s", out)
	}
}

func TestCompatOutJSON(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "report.json")

	code, _ := runRoot(t, "--config", cfg, "-o", outPath, "compatibility")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CompatJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d reports, want 3 (one per format)", len(reports))
	}
	for _, r := range reports {
		if !r.Support || !r.Stream {
			t.Errorf("report %+v: want support=true stream=true", r)
		}
		if r.Model != "m1" || r.BaseURL == "" {
			t.Errorf("report metadata missing: %+v", r)
		}
		hasEvidence := false
		for _, c := range r.Cases {
			if !c.Support {
				t.Errorf("case %s not passing: %+v", c.ID, c)
			}
			if c.Verdict != "PASS" {
				t.Errorf("case %s verdict = %q, want PASS", c.ID, c.Verdict)
			}
			if c.Intent != "positive" && c.Intent != "negative" && c.Intent != "probe" {
				t.Errorf("case %s intent = %q, want a known intent", c.ID, c.Intent)
			}
			if c.Support != (c.Verdict == "PASS") {
				t.Errorf("case %s support = %v but verdict = %q", c.ID, c.Support, c.Verdict)
			}
			if isNegativeID(c.ID) && c.Intent != "negative" {
				t.Errorf("negative case %s intent = %q, want negative", c.ID, c.Intent)
			}
			for _, ex := range c.Evidence {
				if ex.HTTPStatus != 0 && ex.TimingMS.TotalMS > 0 && len(ex.Request) > 0 {
					hasEvidence = true
				}
			}
			switch c.ID {
			case "chat:tool-call", "responses:tool-call", "messages:tool-use":
				if len(c.Evidence) != 2 {
					t.Errorf("tool case %s evidence = %d, want 2 exchanges", c.ID, len(c.Evidence))
				}
			}
		}
		if !hasEvidence {
			t.Errorf("report %s has no populated exchange evidence", r.APIFormat)
		}
	}
	// Failure detail is omitted on pass.
	if reports[0].Cases[0].Detail != "" {
		t.Errorf("passing case has detail %q, want omitted", reports[0].Cases[0].Detail)
	}
}

// isNegativeID reports whether a case ID is one of the negative contracts.
func isNegativeID(id string) bool {
	for _, suffix := range []string{":auth-invalid", ":auth-missing", ":missing-model", ":missing-required", ":invalid-param"} {
		if strings.HasSuffix(id, suffix) {
			return true
		}
	}
	return false
}

func TestLatencyOutJSON(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "latency.json")

	code, _ := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--api-format", "all", "--iterations", "2", "--concurrency", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d reports, want 3", len(reports))
	}
	r := reports[0]
	if r.TotalRequests != 4 || r.Concurrency != 2 || r.Iterations != 2 {
		t.Errorf("run params = %+v, want 2x2=4 requests", r)
	}
	if !r.Stream || r.TTFB == nil || r.TTFT == nil {
		t.Errorf("streamed report must include ttfb/ttft: %+v", r)
	}
	// ElapsedMS is not asserted: against the in-process mock the whole run
	// can complete in under a millisecond, so .Milliseconds() truncates to 0.
	if r.Mode != "latency" || r.Failed != 0 {
		t.Errorf("report fields wrong: %+v", r)
	}
	// Latency mode: no throughput-only indicators.
	if r.TPOT != nil || r.TPS != nil || r.Tokens != nil {
		t.Errorf("latency report must omit tpot/tps/tokens: %+v", r)
	}
}

func TestLatencyDefaults(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "latency")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "50 requests") {
		t.Errorf("latency default should be 10x5=50 requests\noutput:\n%s", out)
	}
}

func TestThroughputDefaults(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "throughput")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "9 requests") {
		t.Errorf("throughput default should be 3x3=9 requests\noutput:\n%s", out)
	}
}

// --input-tokens replaces the built-in prompt with a filler prompt of about
// N tokens and --max-output-tokens pins the generation cap; the run is
// labeled "filler" and the JSON report records the per-request token data.
func TestBenchmarkInputTokensFlag(t *testing.T) {
	var mu sync.Mutex
	var reqs []chat.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chat.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode chat request: %v", err)
			return
		}
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, `{"choices":[{"delta":{"content":"ok"}}]}`)
		sse(w, `{"usage":{"prompt_tokens":201,"completion_tokens":8,"prompt_tokens_details":{"cached_tokens":150}}}`)
		sse(w, "[DONE]")
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "tier.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "throughput",
		"--input-tokens", "200", "--max-output-tokens", "8", "--reasoning-effort", "none",
		"--iterations", "1", "--concurrency", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "prompt=filler:200") {
		t.Errorf("output missing filler prompt label\noutput:\n%s", out)
	}
	if !strings.Contains(out, "Cache:") {
		t.Errorf("output missing cache line\noutput:\n%s", out)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("server saw %d requests, want 2", len(reqs))
	}
	for _, req := range reqs {
		if req.MaxCompletionTokens == nil || *req.MaxCompletionTokens != 8 {
			t.Errorf("max_completion_tokens = %v, want 8", req.MaxCompletionTokens)
		}
		if req.ReasoningEffort != "none" {
			t.Errorf("reasoning_effort = %q, want none", req.ReasoningEffort)
		}
		if len(req.Messages) != 1 {
			t.Fatalf("request messages = %d, want 1", len(req.Messages))
		}
		// FillerPrompt(200) targets ~150 words plus the trailing instruction.
		if words := len(strings.Fields(req.Messages[0].Content)); words < 140 {
			t.Errorf("request prompt = %d words, want filler of ~150", words)
		}
		if req.StreamOptions == nil || !req.StreamOptions.IncludeUsage {
			t.Errorf("stream_options = %+v, want include_usage=true", req.StreamOptions)
		}
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	r := reports[0]
	if r.Prompt != "filler:200" {
		t.Errorf("report prompt = %q, want filler:200", r.Prompt)
	}
	if len(r.Requests) != 2 {
		t.Fatalf("report requests = %d, want 2", len(r.Requests))
	}
	if r.Requests[0].PromptTokens != 201 || r.Requests[0].CachedTokens != 150 {
		t.Errorf("per-request tokens wrong: %+v", r.Requests[0])
	}
	if r.InputTokens != 402 || r.CachedTokens != 300 {
		t.Errorf("input/cached totals = %d/%d, want 402/300", r.InputTokens, r.CachedTokens)
	}
	if r.InputTokensPerSec <= 0 {
		t.Errorf("InputTokensPerSec = %v, want > 0", r.InputTokensPerSec)
	}
}

// --rps runs the benchmark in open-loop rate mode: the text report and JSON
// carry the offering stats (sent/shed/429/achieved/in-flight).
func TestRateModeRun(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "rate.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency",
		"--rps", "20", "--duration", "300ms", "--max-in-flight", "16", "--iterations", "1", "--concurrency", "1")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "rate mode: offered 20.0 req/s") {
		t.Errorf("output missing rate header\noutput:\n%s", out)
	}
	if !strings.Contains(out, "Sent:") || !strings.Contains(out, "HTTP 429:") {
		t.Errorf("output missing rate stats\noutput:\n%s", out)
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	r := reports[0]
	if r.OfferedRPS != 20 || r.DurationMS != 300 {
		t.Errorf("offered/duration = %v/%d, want 20/300", r.OfferedRPS, r.DurationMS)
	}
	// 20 req/s x 0.3s = 6 offered; pacing jitter makes this a range check.
	if r.Sent < 3 || r.Sent > 8 {
		t.Errorf("Sent = %d, want ~6", r.Sent)
	}
	if r.Shed != 0 || r.HTTP429 != 0 || r.Incomplete != 0 {
		t.Errorf("shed/429/incomplete = %d/%d/%d, want 0/0/0", r.Shed, r.HTTP429, r.Incomplete)
	}
	if len(r.Requests) == 0 || r.AchievedRPS <= 0 {
		t.Errorf("requests/achieved = %d/%v, want populated", len(r.Requests), r.AchievedRPS)
	}
}

// Rate mode needs both --rps and --duration; each alone is a usage error.
func TestRateModeFlagValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	code, out := runRoot(t, "--config", cfg, "latency", "--duration", "1m")
	if code != 2 || !strings.Contains(out, "--duration requires --rps") {
		t.Errorf("--duration alone: code = %d, want 2 with explanation\noutput:\n%s", code, out)
	}
	code, out = runRoot(t, "--config", cfg, "latency", "--rps", "20")
	if code != 2 || !strings.Contains(out, "--rps requires --duration") {
		t.Errorf("--rps alone: code = %d, want 2 with explanation\noutput:\n%s", code, out)
	}
}

// The benchmark commands default to the chat format: responses and messages
// are opt-in, so a default run costs 1x, not 3x.
func TestBenchmarkDefaultsToChatFormat(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	for _, mode := range []string{"latency", "throughput"} {
		code, out := runRoot(t, "--config", cfg, mode, "--iterations", "1", "--concurrency", "1")
		if code != 0 {
			t.Fatalf("%s: exit code = %d, want 0\noutput:\n%s", mode, code, out)
		}
		if !strings.Contains(out, "chat:benchmark") {
			t.Errorf("%s: default run missing chat:benchmark\noutput:\n%s", mode, out)
		}
		for _, other := range []string{"responses:benchmark", "messages:benchmark"} {
			if strings.Contains(out, other) {
				t.Errorf("%s: default run must not include %s\noutput:\n%s", mode, other, out)
			}
		}
	}
}

// The cache command defaults to the chat format; messages is opt-in.
func TestCacheDefaultsToChatFormat(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "cache", "--turns", "3")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "chat:cache") {
		t.Errorf("default run missing chat:cache\noutput:\n%s", out)
	}
	if strings.Contains(out, "messages:cache") {
		t.Errorf("default run must not include messages:cache\noutput:\n%s", out)
	}
}

func TestThroughputOutJSON(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "throughput.json")

	code, _ := runRoot(t, "--config", cfg, "-o", outPath, "throughput", "--iterations", "2", "--concurrency", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	r := reports[0]
	if r.Mode != "throughput" {
		t.Errorf("mode = %q, want throughput", r.Mode)
	}
	if r.TotalRequests != 4 || r.Failed != 0 {
		t.Errorf("run params = %+v, want 4 requests, 0 failed", r)
	}
	// Throughput mode: tpot/tps/tokens required, ttfb/ttft also present (streamed).
	if r.TPOT == nil || r.TPS == nil || r.Tokens == nil {
		t.Errorf("throughput report must include tpot/tps/tokens: %+v", r)
	}
	if !r.Stream || r.TTFB == nil || r.TTFT == nil {
		t.Errorf("streamed report must include ttfb/ttft: %+v", r)
	}
}

func TestCacheRun(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "cache", "--api-format", "all", "--turns", "3")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, id := range []string{"chat:cache", "responses:cache", "messages:cache"} {
		if !strings.Contains(out, id) {
			t.Errorf("output missing %q\noutput:\n%s", id, out)
		}
	}
	if got := strings.Count(out, "Verdict: cache observed"); got != 3 {
		t.Errorf("got %d 'cache observed' verdicts, want 3\noutput:\n%s", got, out)
	}
	if !strings.Contains(out, "Failed: 0/3") {
		t.Errorf("output missing success line\noutput:\n%s", out)
	}
}

func TestCacheOutJSON(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "cache.json")

	code, _ := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--api-format", "all", "--turns", "3")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d reports, want 3 (chat + responses + messages)", len(reports))
	}
	for _, r := range reports {
		if r.Verdict != "cache observed" {
			t.Errorf("report %s: verdict = %q, want cache observed", r.APIFormat, r.Verdict)
		}
		if r.APIFormat == "messages" {
			if r.SessionHitRate != nil || r.WarmHitRate != nil {
				t.Errorf("messages default report must omit token rates: %+v", r)
			}
		} else if r.SessionHitRate == nil || *r.SessionHitRate <= 0 {
			t.Errorf("report %s: session rate = %v, want > 0", r.APIFormat, r.SessionHitRate)
		}
		if len(r.Turns) != 3 {
			t.Errorf("report %s: %d turns, want 3", r.APIFormat, len(r.Turns))
		}
		if r.Turns[0].Cached != 0 || r.Turns[1].Cached <= 0 {
			t.Errorf("report %s: cold/warm turn misparsed: %+v", r.APIFormat, r.Turns)
		}
		if r.Model != "m1" || r.BaseURL == "" {
			t.Errorf("report metadata missing: %+v", r)
		}
	}
}

func TestCacheFlagValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	for _, turns := range []string{"0", "1", "99"} {
		code, out := runRoot(t, "--config", cfg, "cache", "--turns", turns)
		if code != 2 {
			t.Errorf("--turns %s: exit code = %d, want 2", turns, code)
		}
		if !strings.Contains(out, "turns must be between") {
			t.Errorf("--turns %s: output missing validation message\noutput:\n%s", turns, out)
		}
	}
	code, out := runRoot(t, "--config", cfg, "--no-stream", "cache")
	if code != 2 || !strings.Contains(out, "--no-stream does not apply") {
		t.Errorf("--no-stream cache: code = %d, want 2 with explanation\noutput:\n%s", code, out)
	}
	code, out = runRoot(t, "--config", cfg, "cache", "--api-format", "nonsense")
	if code != 2 || !strings.Contains(out, "unknown --api-format") {
		t.Errorf("--api-format nonsense cache: code = %d, want 2 with unknown format\noutput:\n%s", code, out)
	}
}

func TestLatencyScenarioShort(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "scenario.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--scenario", "short", "--iterations", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"scenario=short  iterations=2  concurrency=1",
		"Valid: TTFB 2/2  TTFT 2/2  Total 2/2",
		"Slow: >5s 0/2 (all 2)",
		"Assertion: 2/2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 1 {
		t.Fatalf("got %d reports, want 1", len(reports))
	}
	r := reports[0]
	if r.Scenario != "short" || r.Prompt != "short" {
		t.Errorf("scenario/prompt = %q/%q, want short/short", r.Scenario, r.Prompt)
	}
	if r.Iterations != 2 || r.Concurrency != 1 || r.TotalRequests != 2 {
		t.Errorf("run params wrong: %+v", r)
	}
	if r.Assertion == nil || r.Assertion.Checked != 2 || r.Assertion.Passed != 2 {
		t.Errorf("Assertion = %+v, want checked=2 passed=2", r.Assertion)
	}
	if r.Valid == nil || r.Valid.TTFB != 2 || r.Valid.TTFT != 2 || r.Valid.Total != 2 {
		t.Errorf("Valid = %+v, want 2/2/2", r.Valid)
	}
	if r.Slow == nil {
		t.Error("streamed scenario report missing slow")
	}
	if r.StartedAt == "" || r.FinishedAt == "" {
		t.Error("report missing started_at/finished_at")
	}
	if len(r.Requests) != 2 {
		t.Fatalf("Requests = %d, want 2", len(r.Requests))
	}
	for i, req := range r.Requests {
		if req.AnswerOK == nil || !*req.AnswerOK {
			t.Errorf("request[%d].answer_ok = %v, want true", i, req.AnswerOK)
		}
		if req.StartedAt == "" {
			t.Errorf("request[%d] missing started_at", i)
		}
	}
}

func TestLatencyScenarioDefaults(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "latency", "--scenario", "short")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"scenario=short  iterations=20  concurrency=1",
		"20 iters x 1 concurrency = 20 requests",
		"Assertion: 20/20",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
}

func TestLatencyScenarioAllFormats(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "all.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency",
		"--scenario", "all", "--api-format", "all", "--iterations", "1")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if got := strings.Count(out, "scenario="); got != 9 {
		t.Errorf("scenario headers = %d, want 9\noutput:\n%s", got, out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	want := []struct{ format, scenario string }{
		{"chat", "short"}, {"chat", "long-input"}, {"chat", "long-output"},
		{"responses", "short"}, {"responses", "long-input"}, {"responses", "long-output"},
		{"messages", "short"}, {"messages", "long-input"}, {"messages", "long-output"},
	}
	if len(reports) != len(want) {
		t.Fatalf("got %d reports, want %d", len(reports), len(want))
	}
	for i, w := range want {
		r := reports[i]
		if r.APIFormat != w.format || r.Scenario != w.scenario {
			t.Errorf("reports[%d] = %s/%s, want %s/%s", i, r.APIFormat, r.Scenario, w.format, w.scenario)
		}
		if r.Assertion == nil || r.Assertion.Checked != 1 || r.Assertion.Passed != 1 {
			t.Errorf("reports[%d] Assertion = %+v, want 1/1", i, r.Assertion)
		}
	}
}

// wrongAnswerHandler streams a wrong answer to every request.
func wrongAnswerHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, `{"choices":[{"delta":{"content":"wrong"}}]}`)
		sse(w, `{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
		sse(w, "[DONE]")
	}
}

func TestLatencyScenarioAssertionFailure(t *testing.T) {
	server := httptest.NewServer(wrongAnswerHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "wrong.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--scenario", "short", "--iterations", "2")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Assertion: 0/2") {
		t.Errorf("output missing Assertion: 0/2\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	r := reports[0]
	if r.Failed != 0 {
		t.Errorf("Failed = %d, want 0 (transport succeeded)", r.Failed)
	}
	if r.Assertion == nil || r.Assertion.Checked != 2 || r.Assertion.Passed != 0 {
		t.Errorf("Assertion = %+v, want checked=2 passed=0", r.Assertion)
	}
	for i, req := range r.Requests {
		if req.AnswerOK == nil || *req.AnswerOK {
			t.Errorf("request[%d].answer_ok = %v, want false", i, req.AnswerOK)
		}
	}
}

func TestLatencyScenarioValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	code, out := runRoot(t, "--config", cfg, "latency", "--scenario", "nope")
	if code != 2 || !strings.Contains(out, "unknown --scenario") {
		t.Errorf("unknown scenario: code = %d, out = %q", code, out)
	}
	code, out = runRoot(t, "--config", cfg, "latency", "--scenario", "short", "--input-tokens", "10")
	if code != 2 || !strings.Contains(out, "--scenario cannot be combined with --input-tokens or --prompt-salt") {
		t.Errorf("input-tokens conflict: code = %d, out = %q", code, out)
	}
	code, out = runRoot(t, "--config", cfg, "latency", "--scenario", "short", "--rps", "5", "--duration", "1s")
	if code != 2 || !strings.Contains(out, "--scenario cannot be combined with --rps/--duration") {
		t.Errorf("rate conflict: code = %d, out = %q", code, out)
	}
}

func TestLatencyScenarioNoStream(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "--no-stream", "latency", "--scenario", "short", "--iterations", "1")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Assertion: 1/1") || !strings.Contains(out, "Valid: Total 1/1") {
		t.Errorf("non-stream scenario output missing assertion/valid\noutput:\n%s", out)
	}
	if strings.Contains(out, "TTFB:") || strings.Contains(out, "Slow:") {
		t.Errorf("non-stream scenario output must omit TTFB/Slow\noutput:\n%s", out)
	}
}

func TestBenchmarkTimeoutScales(t *testing.T) {
	if got := benchmarkTimeout(0); got != 10*time.Minute {
		t.Errorf("timeout(0) = %v, want 10m", got)
	}
	if got := benchmarkTimeout(5); got != 10*time.Minute {
		t.Errorf("timeout(5) = %v, want 10m floor", got)
	}
	if got := benchmarkTimeout(10); got != 20*time.Minute {
		t.Errorf("timeout(10) = %v, want 20m", got)
	}
}

func TestFreshConnectionFlag(t *testing.T) {
	// Default run reuses one keep-alive connection across serial requests.
	var mu sync.Mutex
	defaultSeen := map[string]bool{}
	base := apiMockHandler(t)
	defaultServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defaultSeen[r.RemoteAddr] = true
		mu.Unlock()
		base(w, r)
	}))
	defer defaultServer.Close()
	cfg := writeConfig(t, t.TempDir(), defaultServer.URL)

	code, out := runRoot(t, "--config", cfg, "latency", "--iterations", "2", "--concurrency", "1")
	if code != 0 {
		t.Fatalf("default run: exit code = %d, want 0\noutput:\n%s", code, out)
	}
	mu.Lock()
	reused := len(defaultSeen)
	mu.Unlock()
	if reused != 1 {
		t.Errorf("default serial run used %d connections, want 1 (keep-alive reuse)", reused)
	}

	// --fresh-connection opens a new connection per request and records it.
	freshSeen := map[string]bool{}
	freshBase := apiMockHandler(t)
	freshServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		freshSeen[r.RemoteAddr] = true
		mu.Unlock()
		freshBase(w, r)
	}))
	defer freshServer.Close()
	freshCfg := writeConfig(t, t.TempDir(), freshServer.URL)
	outPath := filepath.Join(t.TempDir(), "fresh.json")

	code, out = runRoot(t, "--config", freshCfg, "-o", outPath, "latency",
		"--iterations", "2", "--concurrency", "1", "--fresh-connection")
	if code != 0 {
		t.Fatalf("fresh run: exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "fresh_connection=true") {
		t.Errorf("output missing fresh_connection=true\noutput:\n%s", out)
	}
	mu.Lock()
	opened := len(freshSeen)
	mu.Unlock()
	if opened != 2 {
		t.Errorf("fresh-connection run used %d connections, want 2 (one per request)", opened)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if !reports[0].FreshConnection {
		t.Error("report fresh_connection = false, want true")
	}
}

// writeModelsConfig writes a minimal config with the given models.
func writeModelsConfig(t *testing.T, dir, baseURL string, models ...string) string {
	t.Helper()
	path := filepath.Join(dir, "config.yaml")
	content := fmt.Sprintf("base_url: %s\napi_key: test-key\nmodels: [%s]\ncontract_reviewed: true\n", baseURL, strings.Join(models, ", "))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type benchOrderWant struct{ format, model, scenario string }

func TestLatencyScenarioMultiModelOrder(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeModelsConfig(t, t.TempDir(), server.URL, "m1", "m2")
	outPath := filepath.Join(t.TempDir(), "multi.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency",
		"--scenario", "all", "--api-format", "all", "--iterations", "1")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if got := strings.Count(out, "scenario="); got != 18 {
		t.Errorf("scenario headers = %d, want 18\noutput:\n%s", got, out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	var want []benchOrderWant
	for _, f := range []string{"chat", "responses", "messages"} {
		for _, m := range []string{"m1", "m2"} {
			for _, s := range []string{"short", "long-input", "long-output"} {
				want = append(want, benchOrderWant{f, m, s})
			}
		}
	}
	if len(reports) != len(want) {
		t.Fatalf("got %d reports, want %d", len(reports), len(want))
	}
	for i, w := range want {
		r := reports[i]
		if r.APIFormat != w.format || r.Model != w.model || r.Scenario != w.scenario {
			t.Errorf("reports[%d] = %s/%s/%s, want %s/%s/%s",
				i, r.APIFormat, r.Model, r.Scenario, w.format, w.model, w.scenario)
		}
		if r.Assertion == nil || r.Assertion.Checked != 1 || r.Assertion.Passed != 1 {
			t.Errorf("reports[%d] Assertion = %+v, want 1/1", i, r.Assertion)
		}
	}
}

func TestBenchmarkCommandTimeout(t *testing.T) {
	if got := benchmarkCommandTimeout(1, 1, 0, 1, 1); got != 10*time.Minute {
		t.Errorf("single request timeout = %v, want 10m floor", got)
	}
	// 3 scenarios x 3 formats x 2 models x 1 iteration x 1 concurrency = 18.
	if got := benchmarkCommandTimeout(3, 2, 3, 1, 1); got != 18*120*time.Second {
		t.Errorf("scenario multi-model timeout = %v, want 36m", got)
	}
	if got := benchmarkCommandTimeout(1, 1, 0, 10, 5); got != 50*120*time.Second {
		t.Errorf("default latency timeout = %v, want 100m", got)
	}
}

func TestCacheDesignValidation(t *testing.T) {
	cfg := writeConfig(t, t.TempDir(), "http://mock.invalid")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown design", []string{"cache", "--design", "nope"}, "unknown --design"},
		{"session no-stream", []string{"--no-stream", "cache"}, "--no-stream does not apply to cache: sessions are always non-streamed"},
		{"groups no-stream", []string{"--no-stream", "cache", "--design", "groups"}, "--no-stream does not apply to cache --design groups"},
		{"session groups flag", []string{"cache", "--groups", "2"}, "--groups applies only to --design groups"},
		{"session wait flag", []string{"cache", "--cache-wait", "1s"}, "--cache-wait applies only to --design groups"},
		{"groups turns flag", []string{"cache", "--design", "groups", "--turns", "3"}, "--turns applies only to --design session"},
		{"groups range", []string{"cache", "--design", "groups", "--groups", "0"}, "groups must be between"},
		{"groups max", []string{"cache", "--design", "groups", "--groups", "51"}, "groups must be between"},
		{"wait negative", []string{"cache", "--design", "groups", "--cache-wait", "-1s"}, "cache-wait must be >= 0"},
		{"messages contract", []string{"cache", "--messages-total-input", "nope"}, "unknown --messages-total-input"},
	}
	for _, tc := range tests {
		args := append([]string{"--config", cfg}, tc.args...)
		code, out := runRoot(t, args...)
		if code != 2 || !strings.Contains(out, tc.want) {
			t.Errorf("%s: code = %d, want 2 containing %q\noutput:\n%s", tc.name, code, tc.want, out)
		}
	}
}

func TestCacheGroupsRun(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "groups.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--groups", "2", "--cache-wait", "0s")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"design=groups  groups=2  cache_wait=0s",
		"chat:cache-groups", "8 requests",
		"Warm-vs-cold TTFT: median", "Cold pollution: 0",
		"Assertion: 8/8", "Verdict: cache observed", "Failed: 0/8",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 1 {
		t.Fatalf("got %d reports, want 1", len(reports))
	}
	r := reports[0]
	if r.Design != "groups" || r.Groups != 2 || len(r.Phases) != 4 || len(r.Probes) != 8 {
		t.Errorf("report metadata wrong: %+v", r)
	}
	if r.PairedGroups != 2 || r.WarmMinusColdTTFTMS == nil {
		t.Errorf("paired/median = %d/%v, want 2 and a median", r.PairedGroups, r.WarmMinusColdTTFTMS)
	}
	if r.Assertion == nil || r.Assertion.Checked != 8 || r.Assertion.Passed != 8 {
		t.Errorf("Assertion = %+v, want 8/8", r.Assertion)
	}
	warm1 := r.Phases[1]
	if warm1.Phase != "warm1" || warm1.HitFieldObserved != 2 || warm1.HitRequests != 2 || warm1.TokenCoverage == nil {
		t.Errorf("warm1 phase = %+v, want 2 observed hits and coverage", warm1)
	}
	if r.Phases[2].HitRequests != 0 {
		t.Errorf("cold hits = %d, want 0", r.Phases[2].HitRequests)
	}
}

func TestCacheGroupsAllFormats(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "groups-all.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--api-format", "all", "--groups", "1", "--cache-wait", "0s")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, id := range []string{"chat:cache-groups", "responses:cache-groups", "messages:cache-groups"} {
		if !strings.Contains(out, id) {
			t.Errorf("output missing %q\noutput:\n%s", id, out)
		}
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if len(reports) != 3 {
		t.Fatalf("got %d reports, want 3", len(reports))
	}
	for _, r := range reports {
		if len(r.Probes) != 4 || r.Verdict != "cache observed" {
			t.Errorf("report %s probes/verdict = %d/%q", r.APIFormat, len(r.Probes), r.Verdict)
		}
		if r.APIFormat == "messages" {
			if r.TotalInputContract != "unconfirmed" {
				t.Errorf("messages contract = %q, want unconfirmed", r.TotalInputContract)
			}
			if r.Phases[1].TokenCoverage != nil {
				t.Errorf("messages warm1 coverage = %v, want nil for unconfirmed", r.Phases[1].TokenCoverage)
			}
		}
	}
}

func TestCacheGroupsAssertionFailure(t *testing.T) {
	server := httptest.NewServer(wrongAnswerHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "wrong-groups.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--groups", "1", "--cache-wait", "0s")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Assertion: 0/4") {
		t.Errorf("output missing Assertion: 0/4\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	r := reports[0]
	if r.Failed != 0 || r.Assertion == nil || r.Assertion.Checked != 4 || r.Assertion.Passed != 0 {
		t.Errorf("failed/assertion = %d/%+v, want 0/checked=4 passed=0", r.Failed, r.Assertion)
	}
}

func TestCacheGroupsProbeFailureContinues(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":"boom"}`)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "fail-groups.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "cache", "--design", "groups",
		"--groups", "1", "--cache-wait", "0s")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\noutput:\n%s", code, out)
	}
	if calls != 4 {
		t.Errorf("server calls = %d, want 4 (failed probes continue)", calls)
	}
	if !strings.Contains(out, "Failed: 4/4") {
		t.Errorf("output missing Failed: 4/4\noutput:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.CacheGroupsJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatalf("parse report: %v\n%s", err, data)
	}
	if reports[0].Failed != 4 || len(reports[0].Probes) != 4 {
		t.Errorf("failed/probes = %d/%d, want 4/4", reports[0].Failed, len(reports[0].Probes))
	}
}

func TestCacheSessionMessagesContract(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outDefault := filepath.Join(t.TempDir(), "messages-default.json")
	outExclusive := filepath.Join(t.TempDir(), "messages-exclusive.json")

	code, out := runRoot(t, "--config", cfg, "-o", outDefault, "cache",
		"--api-format", "messages", "--turns", "3")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	for _, want := range []string{
		"Total input contract: unconfirmed",
		"Token coverage: n/a (messages total_input unconfirmed; pass --messages-total-input exclusive|inclusive)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("default output missing %q\noutput:\n%s", want, out)
		}
	}
	data, err := os.ReadFile(outDefault)
	if err != nil {
		t.Fatal(err)
	}
	var defReports []runner.CacheJSONReport
	if err := json.Unmarshal(data, &defReports); err != nil {
		t.Fatalf("parse default report: %v\n%s", err, data)
	}
	if defReports[0].TotalInputContract != "unconfirmed" || defReports[0].SessionHitRate != nil {
		t.Errorf("default report contract/rate = %q/%v", defReports[0].TotalInputContract, defReports[0].SessionHitRate)
	}

	code, out = runRoot(t, "--config", cfg, "-o", outExclusive, "cache",
		"--api-format", "messages", "--turns", "3", "--messages-total-input", "exclusive")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "Total input contract: exclusive") {
		t.Errorf("exclusive output missing contract line\noutput:\n%s", out)
	}
	data, err = os.ReadFile(outExclusive)
	if err != nil {
		t.Fatal(err)
	}
	var exReports []runner.CacheJSONReport
	if err := json.Unmarshal(data, &exReports); err != nil {
		t.Fatalf("parse exclusive report: %v\n%s", err, data)
	}
	if exReports[0].TotalInputContract != "exclusive" || exReports[0].SessionHitRate == nil {
		t.Errorf("exclusive report contract/rate = %q/%v, want exclusive with a rate", exReports[0].TotalInputContract, exReports[0].SessionHitRate)
	}
}

func TestCacheTimeoutScales(t *testing.T) {
	if got := cacheTimeout("session", 1, 1, 8, 8, 3*time.Second); got != 8*120*time.Second {
		t.Errorf("session timeout = %v, want 16m", got)
	}
	if got := cacheTimeout("session", 1, 1, 1, 8, 0); got != 10*time.Minute {
		t.Errorf("session floor = %v, want 10m", got)
	}
	// 3 formats x 1 model x 2 groups x 4 probes = 24 requests + 6 waits.
	want := 24*120*time.Second + 6*3*time.Second
	if got := cacheTimeout("groups", 3, 1, 8, 2, 3*time.Second); got != want {
		t.Errorf("groups timeout = %v, want %v", got, want)
	}
}

func TestCacheReasoningEffortFlag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chat.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode chat request: %v", err)
		}
		if req.ReasoningEffort != "none" {
			t.Errorf("reasoning_effort = %q, want none", req.ReasoningEffort)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	code, out := runRoot(t, "--config", cfg, "cache", "--turns", "2", "--reasoning-effort", "none")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
}

// toolPairingReject rejects malformed tool-call histories across the three
// protocols: a tool call with no matching output, or an output with no
// matching call.
func toolPairingReject(path string, raw map[string]json.RawMessage) (msg, param string) {
	decoded := func(key string) ([]map[string]any, bool) {
		v, ok := raw[key]
		if !ok {
			return nil, false
		}
		var items []map[string]any
		if json.Unmarshal(v, &items) != nil {
			return nil, false
		}
		return items, true
	}
	blocks := func(m map[string]any) []map[string]any {
		rawBlocks, _ := m["content"].([]any)
		out := make([]map[string]any, 0, len(rawBlocks))
		for _, rb := range rawBlocks {
			if b, ok := rb.(map[string]any); ok {
				out = append(out, b)
			}
		}
		return out
	}
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		msgs, ok := decoded("messages")
		if !ok {
			return "", ""
		}
		pending := map[string]bool{}
		for _, m := range msgs {
			role, _ := m["role"].(string)
			switch role {
			case "assistant":
				if len(pending) > 0 {
					return "assistant message with tool_calls must be followed by tool messages", "messages"
				}
				calls, _ := m["tool_calls"].([]any)
				for _, c := range calls {
					cm, _ := c.(map[string]any)
					if id, _ := cm["id"].(string); id != "" {
						pending[id] = true
					}
				}
			case "tool":
				id, _ := m["tool_call_id"].(string)
				if !pending[id] {
					return "tool message must respond to a preceding tool call", "messages"
				}
				delete(pending, id)
			default:
				if len(pending) > 0 {
					return "assistant message with tool_calls must be followed by tool messages", "messages"
				}
			}
		}
		if len(pending) > 0 {
			return "assistant message with tool_calls must be followed by tool messages", "messages"
		}
	case strings.HasSuffix(path, "/responses"):
		items, ok := decoded("input")
		if !ok {
			return "", ""
		}
		pending := map[string]bool{}
		for _, it := range items {
			typ, _ := it["type"].(string)
			switch typ {
			case "function_call":
				if id, _ := it["call_id"].(string); id != "" {
					pending[id] = true
				}
			case "function_call_output":
				id, _ := it["call_id"].(string)
				if !pending[id] {
					return "function_call_output must match a preceding function_call", "input"
				}
				delete(pending, id)
			}
		}
		if len(pending) > 0 {
			return "function_call must be followed by function_call_output", "input"
		}
	case strings.HasSuffix(path, "/messages"):
		msgs, ok := decoded("messages")
		if !ok {
			return "", ""
		}
		pending := map[string]bool{}
		for _, m := range msgs {
			role, _ := m["role"].(string)
			switch role {
			case "assistant":
				if len(pending) > 0 {
					return "tool_use must be followed by tool_result", "messages"
				}
				for _, b := range blocks(m) {
					if typ, _ := b["type"].(string); typ == "tool_use" {
						if id, _ := b["id"].(string); id != "" {
							pending[id] = true
						}
					}
				}
			case "user":
				for _, b := range blocks(m) {
					if typ, _ := b["type"].(string); typ == "tool_result" {
						id, _ := b["tool_use_id"].(string)
						if !pending[id] {
							return "tool_result must match a preceding tool_use", "messages"
						}
						delete(pending, id)
					}
				}
				if len(pending) > 0 {
					return "tool_use must be followed by tool_result", "messages"
				}
			default:
				if len(pending) > 0 {
					return "tool_use must be followed by tool_result", "messages"
				}
			}
		}
		if len(pending) > 0 {
			return "tool_use must be followed by tool_result", "messages"
		}
	}
	return "", ""
}

func TestLatencyScenarioReasoning(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)
	outPath := filepath.Join(t.TempDir(), "reasoning.json")

	code, out := runRoot(t, "--config", cfg, "-o", outPath, "latency", "--scenario", "reasoning", "--iterations", "2")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "scenario=reasoning  iterations=2  concurrency=1") {
		t.Errorf("output missing reasoning scenario header:\n%s", out)
	}
	if !strings.Contains(out, "Assertion: 2/2") {
		t.Errorf("output missing reasoning assertion 2/2:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var reports []runner.BenchmarkJSONReport
	if err := json.Unmarshal(data, &reports); err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 || reports[0].Scenario != "reasoning" || reports[0].Prompt != "reasoning" {
		t.Errorf("reports = %+v, want one reasoning scenario", reports)
	}
}

func TestThroughputScenarioReasoningDefaults(t *testing.T) {
	server := httptest.NewServer(apiMockHandler(t))
	defer server.Close()
	cfg := writeConfig(t, t.TempDir(), server.URL)

	code, out := runRoot(t, "--config", cfg, "throughput", "--scenario", "reasoning")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "scenario=reasoning  iterations=3  concurrency=1") {
		t.Errorf("throughput reasoning defaults = wrong:\n%s", out)
	}
}
