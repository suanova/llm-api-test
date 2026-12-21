package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

// probeCase sends one parameter-matrix probe. With a profile it is judged
// against the baseline snapshot; without one it is observation-only.
type probeCase struct {
	client  *Client
	profile *profile.Profile
	id      string
	name    string
	desc    string
	body    func(model string) map[string]any
	facts   func(res *Result) map[string]string
}

func (c *probeCase) ID() string                    { return c.id }
func (c *probeCase) Name() string                  { return c.name }
func (c *probeCase) Desc() string                  { return c.desc }
func (c *probeCase) Intent() registry.CompatIntent { return registry.IntentProbe }

func (c *probeCase) Run(ctx context.Context, model string) *registry.CompatResult {
	body, err := json.Marshal(c.body(model))
	if err != nil {
		return cases.Fail("encode request: %v", err)
	}
	res, err := c.client.SendRaw(ctx, body, registry.AuthDefault)
	if res == nil {
		return cases.Fail("request failed: %v", err)
	}
	if c.facts != nil {
		if f := c.facts(res); len(f) > 0 {
			res.Exchange.Facts = f
		}
	}
	return cases.JudgeProbe(c.profile, c.id, res.Exchange)
}

// stopItems returns n synthetic stop strings.
func stopItems(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("stop_%d", i)
	}
	return out
}

// chatLogprobsPresent reports whether the response body carried a non-null
// choices[0].logprobs object.
func chatLogprobsPresent(res *Result) map[string]string {
	present := "false"
	if choicesRaw := httpx.JSONMember([]byte(res.Raw), "choices"); choicesRaw != nil {
		var choices []map[string]json.RawMessage
		if json.Unmarshal(choicesRaw, &choices) == nil && len(choices) > 0 {
			if lp, ok := choices[0]["logprobs"]; ok && len(lp) > 0 && string(lp) != "null" {
				present = "true"
			}
		}
	}
	return map[string]string{"logprobs_present": present}
}

const (
	chatProbePrompt = "Reply with exactly: OK"
	chatToolPrompt  = "Call the record tool with code=probe, count=1, ok=true."
	chatJSONPrompt  = `Return a JSON object: {"ok": true}`
)

// chatCapabilityBody is the minimal request used by capability probes.
func chatCapabilityBody(model, prompt string) map[string]any {
	return map[string]any{
		"model": model,
		"messages": []any{
			map[string]any{"role": "user", "content": prompt},
		},
		"max_tokens": 256,
	}
}

// chatReasoningPresent records reasoning_content presence on a 2xx response.
func chatReasoningPresent(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	if res.ReasoningContent != "" {
		v = "true"
	}
	return map[string]string{"reasoning_present": v}
}

// chatReasoningBudgetFacts records reasoning presence and whether a small
// output budget ended in finish_reason=length.
func chatReasoningBudgetFacts(res *Result) map[string]string {
	facts := chatReasoningPresent(res)
	if facts == nil {
		return nil
	}
	exhausted := "false"
	if res.Finish == "length" {
		exhausted = "true"
	}
	facts["budget_exhausted"] = exhausted
	return facts
}

// chatJSONEscapeFact records whether a JSON-mode response preserved escaped
// quotes, backslashes, newlines and non-ASCII characters.
func chatJSONEscapeFact(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	if cases.JSONEscapeOK(res.Content) {
		v = "true"
	}
	return map[string]string{"json_escape_ok": v}
}

// chatToolArgsSchemaOK records whether a strict-mode tool call returned
// arguments matching the record schema.
func chatToolArgsSchemaOK(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	ok := len(res.ToolCalls) == 1 &&
		res.ToolCalls[0].Function.Name == "record" &&
		cases.CheckRecordToolArgs([]byte(res.ToolCalls[0].Function.Arguments)) == nil
	v := "false"
	if ok {
		v = "true"
	}
	return map[string]string{"tool_args_schema_ok": v}
}

// chatToolCallPresent records tool_calls presence on a 2xx response.
func chatToolCallPresent(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	if len(res.ToolCalls) > 0 {
		v = "true"
	}
	return map[string]string{"tool_call_present": v}
}

// chatRecordTool builds a fresh function tool fixture with the given name.
func chatRecordTool(name string) map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        name,
			"description": "Record the supplied values and return a receipt.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code":  map[string]any{"type": "string"},
					"count": map[string]any{"type": "integer"},
					"ok":    map[string]any{"type": "boolean"},
				},
				"required": []any{"code", "count", "ok"},
			},
		},
	}
}

// chatWeatherTool builds the get_weather tool fixture used by history probes.
func chatWeatherTool() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "get_weather",
			"description": "Get the weather for a location",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"location": map[string]any{"type": "string"},
				},
				"required": []any{"location"},
			},
		},
	}
}

func chatImageURLBlock(dataURL, detail string) map[string]any {
	return map[string]any{
		"type":      "image_url",
		"image_url": map[string]any{"url": dataURL, "detail": detail},
	}
}

func chatFileImageBlock(dataURL, filename string) map[string]any {
	return map[string]any{
		"type":      "file",
		"file_data": dataURL,
		"filename":  filename,
	}
}

func chatVisionBody(messages []any) func(string) map[string]any {
	return func(model string) map[string]any {
		b := chatCapabilityBody(model, "")
		b["messages"] = messages
		b["reasoning_effort"] = "none"
		return b
	}
}

// chatVisionUser builds a single user message with a text prompt followed by
// the supplied content blocks.
func chatVisionUser(prompt string, blocks ...any) []any {
	content := []any{map[string]any{"type": "text", "text": prompt}}
	content = append(content, blocks...)
	return []any{map[string]any{"role": "user", "content": content}}
}

func chatImageAnswerOK(want int) func(*Result) map[string]string {
	return func(res *Result) map[string]string {
		if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
			return nil
		}
		v := "false"
		if cases.VisionAnswerOK(res.Content, want) {
			v = "true"
		}
		return map[string]string{"image_answer_ok": v}
	}
}

// chatReasoningHistoryBody builds a multi-turn reasoning history probe body.
// With tools the last message is a tool result and the assistant tool call
// history carries reasoning_content when withReasoning is true; without tools
// a plain assistant turn carries reasoning_content.
func chatReasoningHistoryBody(prompt string, withTools, withReasoning bool) func(string) map[string]any {
	return func(model string) map[string]any {
		if !withTools {
			return map[string]any{
				"model": model,
				"messages": []any{
					map[string]any{"role": "user", "content": prompt},
					map[string]any{
						"role":              "assistant",
						"content":           "OK",
						"reasoning_content": "I will reply OK.",
					},
					map[string]any{"role": "user", "content": prompt},
				},
				"thinking":   map[string]any{"type": "enabled"},
				"max_tokens": 256,
			}
		}
		assistant := map[string]any{
			"role":    "assistant",
			"content": "Calling record.",
			"tool_calls": []any{
				map[string]any{
					"id":   "call_probe_1",
					"type": "function",
					"function": map[string]any{
						"name":      "record",
						"arguments": `{"code":"probe","count":1,"ok":true}`,
					},
				},
			},
		}
		if withReasoning {
			assistant["reasoning_content"] = "The user wants the record tool called with code=probe, count=1, ok=true."
		}
		return map[string]any{
			"model": model,
			"messages": []any{
				map[string]any{"role": "user", "content": prompt},
				assistant,
				map[string]any{
					"role":         "tool",
					"tool_call_id": "call_probe_1",
					"content":      `{"receipt":"R1"}`,
				},
			},
			"thinking":         map[string]any{"type": "enabled"},
			"reasoning_effort": "high",
			"max_tokens":       256,
			"tools":            []any{chatRecordTool("record")},
		}
	}
}

// chatToolHistoryContinuationBody builds a multi-turn history with a completed
// tool exchange in the middle, followed by another assistant/user turn.
func chatToolHistoryContinuationBody(model string) map[string]any {
	return map[string]any{
		"model": model,
		"messages": []any{
			map[string]any{"role": "user", "content": "What is the weather in Shanghai?"},
			map[string]any{
				"role":    "assistant",
				"content": "Checking the weather.",
				"tool_calls": []any{map[string]any{
					"id":   "call_hist_1",
					"type": "function",
					"function": map[string]any{
						"name":      "get_weather",
						"arguments": `{"location":"Shanghai"}`,
					},
				}},
			},
			map[string]any{"role": "tool", "tool_call_id": "call_hist_1", "content": `{"temperature_c":21}`},
			map[string]any{"role": "assistant", "content": "It is 21C in Shanghai."},
			map[string]any{"role": "user", "content": "Reply with exactly: OK"},
		},
		"reasoning_effort": "none",
		"max_tokens":       256,
		"tools":            []any{chatWeatherTool()},
	}
}

// probeCases are the sampling and capability probes for the chat format.
func probeCases(client *Client, prof *profile.Profile) []registry.CompatCase {
	base := chatBaseBody
	with := func(key string, val any) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b[key] = val
			return b
		}
	}
	withLogprobs := func(top int) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b["logprobs"] = true
			b["top_logprobs"] = top
			return b
		}
	}
	mk := func(name, desc string, body func(string) map[string]any, facts func(*Result) map[string]string) registry.CompatCase {
		return &probeCase{client: client, profile: prof, id: "chat:" + name, name: name, desc: desc, body: body, facts: facts}
	}
	capWith := func(prompt string, patch func(map[string]any)) func(string) map[string]any {
		return func(model string) map[string]any {
			b := chatCapabilityBody(model, prompt)
			patch(b)
			return b
		}
	}
	off := func(b map[string]any) { b["reasoning_effort"] = "none" }
	both := func(fns ...func(map[string]any)) func(map[string]any) {
		return func(b map[string]any) {
			for _, fn := range fns {
				fn(b)
			}
		}
	}
	toolChoiceNamed := func(name string) map[string]any {
		return map[string]any{"type": "function", "function": map[string]any{"name": name}}
	}
	jsonSchemaFormat := map[string]any{
		"type": "json_schema",
		"json_schema": map[string]any{
			"name": "probe",
			"schema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"ok": map[string]any{"type": "boolean"}},
				"required":   []any{"ok"},
			},
		},
	}
	return []registry.CompatCase{
		mk("probe-temperature-0", "POST /v1/chat/completions probe temperature=0", with("temperature", 0), nil),
		mk("probe-temperature-2", "POST /v1/chat/completions probe temperature=2", with("temperature", 2), nil),
		mk("probe-temperature-below", "POST /v1/chat/completions probe temperature=-0.1", with("temperature", -0.1), nil),
		mk("probe-temperature-above", "POST /v1/chat/completions probe temperature=2.1", with("temperature", 2.1), nil),
		mk("probe-top_p-0", "POST /v1/chat/completions probe top_p=0", with("top_p", 0), nil),
		mk("probe-top_p-1", "POST /v1/chat/completions probe top_p=1", with("top_p", 1), nil),
		mk("probe-top_p-above", "POST /v1/chat/completions probe top_p=1.1", with("top_p", 1.1), nil),
		mk("probe-top_p-0.5", "POST /v1/chat/completions probe top_p=0.5", with("top_p", 0.5), nil),
		mk("probe-stop-16", "POST /v1/chat/completions probe stop list of 16", with("stop", stopItems(16)), nil),
		mk("probe-stop-17", "POST /v1/chat/completions probe stop list of 17", with("stop", stopItems(17)), nil),
		mk("probe-stop-string", "POST /v1/chat/completions probe stop single string", with("stop", "STOP"), nil),
		mk("probe-logprobs-0", "POST /v1/chat/completions probe logprobs top_logprobs=0", withLogprobs(0), chatLogprobsPresent),
		mk("probe-logprobs-20", "POST /v1/chat/completions probe logprobs top_logprobs=20", withLogprobs(20), chatLogprobsPresent),
		mk("probe-logprobs-21", "POST /v1/chat/completions probe logprobs top_logprobs=21", withLogprobs(21), nil),
		mk("probe-max-completion-tokens-0", "POST /v1/chat/completions probe max_completion_tokens=0", with("max_completion_tokens", 0), nil),
		mk("probe-stream-options-without-stream", "POST /v1/chat/completions probe stream_options without stream",
			with("stream_options", map[string]any{"include_usage": true}), nil),
		mk("probe-stream-invalid", "POST /v1/chat/completions probe invalid stream type", with("stream", "invalid"), nil),

		// Thinking / reasoning.
		mk("probe-reasoning-effort-none", "POST /v1/chat/completions probe reasoning_effort=none",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "none" }), chatReasoningPresent),
		mk("probe-reasoning-effort-low", "POST /v1/chat/completions probe reasoning_effort=low",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "low" }), chatReasoningPresent),
		mk("probe-reasoning-effort-high", "POST /v1/chat/completions probe reasoning_effort=high",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "high" }), chatReasoningPresent),
		mk("probe-reasoning-effort-max", "POST /v1/chat/completions probe reasoning_effort=max",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "max" }), chatReasoningPresent),
		mk("probe-reasoning-effort-minimal", "POST /v1/chat/completions probe reasoning_effort=minimal",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "minimal" }), chatReasoningPresent),
		mk("probe-reasoning-effort-medium", "POST /v1/chat/completions probe reasoning_effort=medium",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "medium" }), chatReasoningPresent),
		mk("probe-reasoning-effort-xhigh", "POST /v1/chat/completions probe reasoning_effort=xhigh",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "xhigh" }), chatReasoningPresent),
		mk("probe-reasoning-effort-ultra", "POST /v1/chat/completions probe reasoning_effort=ultra",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "ultra" }), chatReasoningPresent),
		mk("probe-reasoning-effort-invalid", "POST /v1/chat/completions probe reasoning_effort=invalid_effort",
			capWith(chatProbePrompt, func(b map[string]any) { b["reasoning_effort"] = "invalid_effort" }), nil),
		mk("probe-thinking-disabled", "POST /v1/chat/completions probe thinking.type=disabled",
			capWith(chatProbePrompt, func(b map[string]any) { b["thinking"] = map[string]any{"type": "disabled"} }), chatReasoningPresent),
		mk("probe-thinking-enabled", "POST /v1/chat/completions probe thinking.type=enabled",
			capWith(chatProbePrompt, func(b map[string]any) { b["thinking"] = map[string]any{"type": "enabled"} }), chatReasoningPresent),
		mk("probe-thinking-default", "POST /v1/chat/completions probe default thinking",
			capWith(chatProbePrompt, func(map[string]any) {}), chatReasoningPresent),
		mk("probe-thinking-budget", "POST /v1/chat/completions probe thinking with a small output budget",
			capWith(cases.TruncationPrompt, func(b map[string]any) {
				b["thinking"] = map[string]any{"type": "enabled"}
				b["max_tokens"] = cases.TruncationMaxTokens
			}), chatReasoningBudgetFacts),

		// Tools.
		mk("probe-tool-choice-none", "POST /v1/chat/completions probe tool_choice=none",
			capWith(chatToolPrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool("record")}
				b["tool_choice"] = "none"
			})), chatToolCallPresent),
		mk("probe-tool-choice-required", "POST /v1/chat/completions probe tool_choice=required",
			capWith(chatToolPrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool("record")}
				b["tool_choice"] = "required"
			})), chatToolCallPresent),
		mk("probe-tool-choice-named", "POST /v1/chat/completions probe tool_choice named function",
			capWith(chatToolPrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool("record")}
				b["tool_choice"] = toolChoiceNamed("record")
			})), chatToolCallPresent),
		mk("probe-tool-name-128", "POST /v1/chat/completions probe tool name length 128",
			capWith(chatProbePrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool(strings.Repeat("t", 128))}
			})), nil),
		mk("probe-tool-name-129", "POST /v1/chat/completions probe tool name length 129",
			capWith(chatProbePrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool(strings.Repeat("t", 129))}
			})), nil),
		mk("probe-tool-name-invalid", "POST /v1/chat/completions probe tool name invalid characters",
			capWith(chatProbePrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool("bad name!")}
			})), nil),
		mk("probe-tool-name-duplicate", "POST /v1/chat/completions probe duplicate tool names",
			capWith(chatProbePrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool("record"), chatRecordTool("record")}
			})), nil),
		mk("probe-tool-schema-empty", "POST /v1/chat/completions probe empty tool schema",
			capWith(chatProbePrompt, both(off, func(b map[string]any) {
				tool := chatRecordTool("record")
				fn := tool["function"].(map[string]any)
				fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
				b["tools"] = []any{tool}
			})), nil),
		mk("probe-tool-strict", "POST /v1/chat/completions probe tool strict=true",
			capWith(chatToolPrompt, both(off, func(b map[string]any) {
				tool := chatRecordTool("record")
				fn := tool["function"].(map[string]any)
				fn["strict"] = true
				b["tools"] = []any{tool}
				b["tool_choice"] = "required"
			})), chatToolArgsSchemaOK),
		mk("probe-multi-tool", "POST /v1/chat/completions probe multiple tools",
			capWith(chatToolPrompt, both(off, func(b map[string]any) {
				b["tools"] = []any{chatRecordTool("record"), chatRecordTool("receipt")}
				b["tool_choice"] = "required"
			})), chatToolCallPresent),
		mk("probe-tool-thinking", "POST /v1/chat/completions probe thinking with required tool",
			capWith(chatToolPrompt, func(b map[string]any) {
				b["thinking"] = map[string]any{"type": "enabled"}
				b["tools"] = []any{chatRecordTool("record")}
				b["tool_choice"] = "required"
			}), chatToolCallPresent),
		mk("probe-reasoning-history-tools", "POST /v1/chat/completions probe reasoning history with tools",
			chatReasoningHistoryBody(chatToolPrompt, true, true), nil),
		mk("probe-reasoning-history-tools-missing", "POST /v1/chat/completions probe reasoning history missing content",
			chatReasoningHistoryBody(chatToolPrompt, true, false), nil),
		mk("probe-reasoning-history-no-tools", "POST /v1/chat/completions probe reasoning history without tools",
			chatReasoningHistoryBody(chatProbePrompt, false, true), nil),
		mk("probe-tool-history-continuation", "POST /v1/chat/completions probe tool history continuation",
			chatToolHistoryContinuationBody, nil),

		// Structured output / output budget.
		mk("probe-response-format-json-object", "POST /v1/chat/completions probe response_format=json_object",
			capWith(chatJSONPrompt, both(off, func(b map[string]any) {
				b["response_format"] = map[string]any{"type": "json_object"}
			})), nil),
		mk("probe-response-format-json-schema", "POST /v1/chat/completions probe response_format=json_schema",
			capWith(chatJSONPrompt, both(off, func(b map[string]any) {
				b["response_format"] = jsonSchemaFormat
			})), nil),
		mk("probe-response-format-invalid", "POST /v1/chat/completions probe response_format=invalid",
			capWith(chatJSONPrompt, both(off, func(b map[string]any) {
				b["response_format"] = map[string]any{"type": "invalid"}
			})), nil),
		mk("probe-json-escape", "POST /v1/chat/completions probe JSON output escaping",
			capWith(cases.JSONEscapePrompt, both(off, func(b map[string]any) {
				b["response_format"] = map[string]any{"type": "json_object"}
			})), chatJSONEscapeFact),
		mk("probe-max-tokens-field-0", "POST /v1/chat/completions probe max_tokens=0",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["max_tokens"] = 0 })), nil),
		mk("probe-max-tokens-field-below", "POST /v1/chat/completions probe max_tokens=-1",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["max_tokens"] = -1 })), nil),
		mk("probe-max-tokens-upper", "POST /v1/chat/completions probe max_tokens=393216",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["max_tokens"] = 393216 })), nil),
		mk("probe-max-tokens-over", "POST /v1/chat/completions probe max_tokens=393217",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["max_tokens"] = 393217 })), nil),

		// Sampling / protocol additions.
		mk("probe-user-id-512", "POST /v1/chat/completions probe user_id length 512",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["user_id"] = strings.Repeat("u", 512) })), nil),
		mk("probe-user-id-513", "POST /v1/chat/completions probe user_id length 513",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["user_id"] = strings.Repeat("u", 513) })), nil),
		mk("probe-user-id-invalid", "POST /v1/chat/completions probe user_id invalid characters",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["user_id"] = "bad user@id" })), nil),
		mk("probe-frequency-penalty", "POST /v1/chat/completions probe frequency_penalty=0.5",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["frequency_penalty"] = 0.5 })), nil),
		mk("probe-presence-penalty", "POST /v1/chat/completions probe presence_penalty=0.5",
			capWith(chatProbePrompt, both(off, func(b map[string]any) { b["presence_penalty"] = 0.5 })), nil),

		// Vision.
		mk("probe-image-png", "POST /v1/chat/completions probe inline PNG image",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("png"), "original"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-jpeg", "POST /v1/chat/completions probe inline JPEG image",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("jpeg"), "original"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-gif", "POST /v1/chat/completions probe inline GIF image",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("gif"), "original"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-webp", "POST /v1/chat/completions probe inline WebP image",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("webp"), "original"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-low", "POST /v1/chat/completions probe image detail=low",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("png"), "low"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-high", "POST /v1/chat/completions probe image detail=high",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("png"), "high"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-auto", "POST /v1/chat/completions probe image detail=auto",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("png"), "auto"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-invalid", "POST /v1/chat/completions probe image detail=invalid_detail",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionImageDataURL("png"), "invalid_detail"))),
			nil),
		mk("probe-image-mime-mismatch", "POST /v1/chat/completions probe PNG bytes declared as image/jpeg",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionPNGDeclaredAsJPEGDataURL(), "original"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-file-data", "POST /v1/chat/completions probe inline file_data image",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatFileImageBlock(cases.VisionImageDataURL("png"), "probe.png"))),
			chatImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-two-images", "POST /v1/chat/completions probe two inline images",
			chatVisionBody(chatVisionUser(cases.VisionTwoPrompt,
				chatImageURLBlock(cases.VisionImageDataURL("png"), "original"),
				chatImageURLBlock(cases.VisionImageDataURL("png"), "original"))),
			chatImageAnswerOK(cases.VisionTwoImagesTotal)),
		mk("probe-image-corrupt", "POST /v1/chat/completions probe corrupt image data",
			chatVisionBody(chatVisionUser(cases.VisionSinglePrompt, chatImageURLBlock(cases.VisionCorruptDataURL(), "original"))),
			nil),
		mk("probe-image-role-system", "POST /v1/chat/completions probe image in system message",
			chatVisionBody([]any{
				map[string]any{"role": "system", "content": []any{
					map[string]any{"type": "text", "text": cases.VisionSinglePrompt},
					chatImageURLBlock(cases.VisionImageDataURL("png"), "original"),
				}},
				map[string]any{"role": "user", "content": "Reply with OK."},
			}), nil),
		mk("probe-image-role-assistant", "POST /v1/chat/completions probe image in assistant message",
			chatVisionBody([]any{
				map[string]any{"role": "user", "content": "Reply with OK."},
				map[string]any{"role": "assistant", "content": []any{
					map[string]any{"type": "text", "text": cases.VisionSinglePrompt},
					chatImageURLBlock(cases.VisionImageDataURL("png"), "original"),
				}},
			}), nil),
	}
}
