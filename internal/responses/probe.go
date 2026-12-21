package responses

import (
	"context"
	"encoding/json"
	"strings"

	"llm-api-test/internal/cases"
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

const (
	responsesProbePrompt = "Reply with exactly: OK"
	responsesToolPrompt  = "Call the record tool with code=probe, count=1, ok=true."
	responsesJSONPrompt  = `Return a JSON object: {"ok": true}`
)

// responsesCapabilityBody is the minimal request used by capability probes.
func responsesCapabilityBody(model, prompt string) map[string]any {
	return map[string]any{
		"model":             model,
		"input":             prompt,
		"max_output_tokens": 256,
		"reasoning":         map[string]any{"effort": "none"},
	}
}

// responsesReasoningPresent records whether a 2xx response output carried a
// reasoning item.
func responsesReasoningPresent(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	for _, item := range res.OutputItems {
		var it struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(item, &it) == nil && it.Type == "reasoning" {
			v = "true"
			break
		}
	}
	return map[string]string{"reasoning_present": v}
}

// responsesReasoningBudgetFacts records reasoning presence and whether a small
// output budget ended with status incomplete.
func responsesReasoningBudgetFacts(res *Result) map[string]string {
	facts := responsesReasoningPresent(res)
	if facts == nil {
		return nil
	}
	exhausted := "false"
	if res.Finish == "incomplete" {
		exhausted = "true"
	}
	facts["budget_exhausted"] = exhausted
	return facts
}

// responsesJSONEscapeFact records whether a JSON-mode response preserved
// escaped quotes, backslashes, newlines and non-ASCII characters.
func responsesJSONEscapeFact(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	if cases.JSONEscapeOK(res.Content) {
		v = "true"
	}
	return map[string]string{"json_escape_ok": v}
}

// responsesToolCallPresent records function_call presence on a 2xx response.
func responsesToolCallPresent(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	if len(res.ToolCalls) > 0 {
		v = "true"
	}
	return map[string]string{"tool_call_present": v}
}

// responsesRecordTool builds a fresh flat function tool fixture.
func responsesRecordTool(name string) map[string]any {
	return map[string]any{
		"type":        "function",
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
	}
}

// responsesWeatherTool builds the get_weather function tool fixture.
func responsesWeatherTool() map[string]any {
	return map[string]any{
		"type":        "function",
		"name":        "get_weather",
		"description": "Get the weather for a location",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"location": map[string]any{"type": "string"},
			},
			"required": []any{"location"},
		},
	}
}

func responsesInputTextBlock(text string) map[string]any {
	return map[string]any{"type": "input_text", "text": text}
}

func responsesInputImageBlock(dataURL, detail string) map[string]any {
	return map[string]any{"type": "input_image", "image_url": dataURL, "detail": detail}
}

func responsesVisionBody(items []any) func(string) map[string]any {
	return func(model string) map[string]any {
		b := responsesCapabilityBody(model, "")
		b["input"] = items
		return b
	}
}

// responsesVisionUser builds a single user input item with a text prompt
// followed by the supplied content blocks.
func responsesVisionUser(prompt string, blocks ...any) []any {
	content := []any{responsesInputTextBlock(prompt)}
	content = append(content, blocks...)
	return []any{map[string]any{"role": "user", "content": content}}
}

func responsesImageAnswerOK(want int) func(*Result) map[string]string {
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

// responsesReasoningHistoryBody builds a multi-turn reasoning history probe
// body. With tools the input ends in a function_call_output and the assistant
// function_call history is preceded by a reasoning item when withReasoning is
// true; without tools a plain assistant turn is preceded by a reasoning item.
func responsesReasoningHistoryBody(prompt string, withTools, withReasoning bool) func(string) map[string]any {
	return func(model string) map[string]any {
		reasoningItem := map[string]any{
			"type": "reasoning",
			"content": []any{
				map[string]any{"type": "reasoning_text", "text": "I will reply OK."},
			},
		}
		if !withTools {
			items := []any{map[string]any{"role": "user", "content": prompt}}
			if withReasoning {
				items = append(items, reasoningItem)
			}
			items = append(items,
				map[string]any{"role": "assistant", "content": "OK"},
				map[string]any{"role": "user", "content": prompt},
			)
			return map[string]any{
				"model":             model,
				"input":             items,
				"reasoning":         map[string]any{"effort": "high"},
				"max_output_tokens": 256,
			}
		}
		items := []any{map[string]any{"role": "user", "content": prompt}}
		if withReasoning {
			items = append(items, reasoningItem)
		}
		items = append(items,
			map[string]any{
				"type":      "function_call",
				"id":        "fc_probe_1",
				"call_id":   "call_probe_1",
				"name":      "record",
				"arguments": `{"code":"probe","count":1,"ok":true}`,
			},
			map[string]any{
				"type":    "function_call_output",
				"call_id": "call_probe_1",
				"output":  `{"receipt":"R1"}`,
			},
		)
		return map[string]any{
			"model":             model,
			"input":             items,
			"reasoning":         map[string]any{"effort": "high"},
			"max_output_tokens": 256,
			"tools":             []any{responsesRecordTool("record")},
		}
	}
}

// responsesToolHistoryContinuationBody builds a history with a completed
// function call exchange in the middle, followed by another assistant/user
// turn.
func responsesToolHistoryContinuationBody(model string) map[string]any {
	return map[string]any{
		"model": model,
		"input": []any{
			map[string]any{"role": "user", "content": "What is the weather in Shanghai?"},
			map[string]any{
				"type":      "function_call",
				"id":        "fc_hist_1",
				"call_id":   "call_hist_1",
				"name":      "get_weather",
				"arguments": `{"location":"Shanghai"}`,
			},
			map[string]any{
				"type":    "function_call_output",
				"call_id": "call_hist_1",
				"output":  `{"temperature_c":21}`,
			},
			map[string]any{"role": "assistant", "content": "It is 21C in Shanghai."},
			map[string]any{"role": "user", "content": "Reply with exactly: OK"},
		},
		"reasoning":         map[string]any{"effort": "none"},
		"max_output_tokens": 256,
		"tools":             []any{responsesWeatherTool()},
	}
}

// probeCases are the sampling and capability probes for the responses format.
func probeCases(client *Client, prof *profile.Profile) []registry.CompatCase {
	base := responsesBaseBody
	with := func(key string, val any) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b[key] = val
			return b
		}
	}
	mk := func(name, desc string, body func(string) map[string]any, facts func(*Result) map[string]string) registry.CompatCase {
		return &probeCase{client: client, profile: prof, id: "responses:" + name, name: name, desc: desc, body: body, facts: facts}
	}
	capWith := func(prompt string, patch func(map[string]any)) func(string) map[string]any {
		return func(model string) map[string]any {
			b := responsesCapabilityBody(model, prompt)
			patch(b)
			return b
		}
	}
	jsonSchemaFormat := map[string]any{
		"type": "json_schema",
		"name": "probe",
		"schema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"ok": map[string]any{"type": "boolean"}},
			"required":   []any{"ok"},
		},
	}
	return []registry.CompatCase{
		mk("probe-temperature-0", "POST /responses probe temperature=0", with("temperature", 0), nil),
		mk("probe-temperature-2", "POST /responses probe temperature=2", with("temperature", 2), nil),
		mk("probe-temperature-below", "POST /responses probe temperature=-0.1", with("temperature", -0.1), nil),
		mk("probe-temperature-above", "POST /responses probe temperature=2.1", with("temperature", 2.1), nil),
		mk("probe-top_p-0", "POST /responses probe top_p=0", with("top_p", 0), nil),
		mk("probe-top_p-1", "POST /responses probe top_p=1", with("top_p", 1), nil),
		mk("probe-top_p-above", "POST /responses probe top_p=1.1", with("top_p", 1.1), nil),
		mk("probe-top_p-0.5", "POST /responses probe top_p=0.5", with("top_p", 0.5), nil),
		mk("probe-stream-invalid", "POST /responses probe invalid stream type", with("stream", "invalid"), nil),
		mk("probe-max-tokens-0", "POST /responses probe max_output_tokens=0", with("max_output_tokens", 0), nil),

		// Reasoning.
		mk("probe-reasoning-effort-none", "POST /responses probe reasoning.effort=none",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "none"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-low", "POST /responses probe reasoning.effort=low",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "low"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-high", "POST /responses probe reasoning.effort=high",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "high"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-max", "POST /responses probe reasoning.effort=max",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "max"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-minimal", "POST /responses probe reasoning.effort=minimal",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "minimal"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-medium", "POST /responses probe reasoning.effort=medium",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "medium"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-xhigh", "POST /responses probe reasoning.effort=xhigh",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "xhigh"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-ultra", "POST /responses probe reasoning.effort=ultra",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "ultra"} }), responsesReasoningPresent),
		mk("probe-reasoning-effort-invalid", "POST /responses probe reasoning.effort=invalid_effort",
			capWith(responsesProbePrompt, func(b map[string]any) { b["reasoning"] = map[string]any{"effort": "invalid_effort"} }), nil),
		mk("probe-reasoning-summary-auto", "POST /responses probe reasoning.summary=auto",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["reasoning"] = map[string]any{"effort": "none", "summary": "auto"}
			}), nil),
		mk("probe-reasoning-default", "POST /responses probe default reasoning",
			capWith(responsesProbePrompt, func(b map[string]any) { delete(b, "reasoning") }), responsesReasoningPresent),
		mk("probe-thinking-budget", "POST /responses probe reasoning with a small output budget",
			capWith(cases.TruncationPrompt, func(b map[string]any) {
				b["reasoning"] = map[string]any{"effort": "high"}
				b["max_output_tokens"] = cases.TruncationMaxTokens
			}), responsesReasoningBudgetFacts),

		// Structured output / decoding.
		mk("probe-text-format-text", "POST /responses probe text.format=text",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["text"] = map[string]any{"format": map[string]any{"type": "text"}}
			}), nil),
		mk("probe-text-format-json-object", "POST /responses probe text.format=json_object",
			capWith(responsesJSONPrompt, func(b map[string]any) {
				b["text"] = map[string]any{"format": map[string]any{"type": "json_object"}}
			}), nil),
		mk("probe-text-format-json-schema", "POST /responses probe text.format=json_schema",
			capWith(responsesJSONPrompt, func(b map[string]any) {
				b["text"] = map[string]any{"format": jsonSchemaFormat}
			}), nil),
		mk("probe-text-format-invalid", "POST /responses probe text.format=invalid",
			capWith(responsesJSONPrompt, func(b map[string]any) {
				b["text"] = map[string]any{"format": map[string]any{"type": "invalid"}}
			}), nil),
		mk("probe-json-escape", "POST /responses probe JSON output escaping",
			capWith(cases.JSONEscapePrompt, func(b map[string]any) {
				b["text"] = map[string]any{"format": map[string]any{"type": "json_object"}}
			}), responsesJSONEscapeFact),
		mk("probe-text-verbosity-low", "POST /responses probe text.verbosity=low",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["text"] = map[string]any{"verbosity": "low"}
			}), nil),
		mk("probe-top-logprobs-0", "POST /responses probe top_logprobs=0",
			capWith(responsesProbePrompt, func(b map[string]any) { b["top_logprobs"] = 0 }), nil),
		mk("probe-top-logprobs-20", "POST /responses probe top_logprobs=20",
			capWith(responsesProbePrompt, func(b map[string]any) { b["top_logprobs"] = 20 }), nil),
		mk("probe-top-logprobs-21", "POST /responses probe top_logprobs=21",
			capWith(responsesProbePrompt, func(b map[string]any) { b["top_logprobs"] = 21 }), nil),
		mk("probe-max-tokens-below", "POST /responses probe max_output_tokens=-1",
			capWith(responsesProbePrompt, func(b map[string]any) { b["max_output_tokens"] = -1 }), nil),

		// Tools.
		mk("probe-tool-choice-none", "POST /responses probe tool_choice=none",
			capWith(responsesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool("record")}
				b["tool_choice"] = "none"
			}), responsesToolCallPresent),
		mk("probe-tool-choice-required", "POST /responses probe tool_choice=required",
			capWith(responsesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool("record")}
				b["tool_choice"] = "required"
			}), responsesToolCallPresent),
		mk("probe-tool-choice-named", "POST /responses probe named function tool_choice",
			capWith(responsesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool("record")}
				b["tool_choice"] = map[string]any{"type": "function", "name": "record"}
			}), responsesToolCallPresent),
		mk("probe-tool-thinking-required", "POST /responses probe thinking with required tool",
			capWith(responsesToolPrompt, func(b map[string]any) {
				b["reasoning"] = map[string]any{"effort": "high"}
				b["tools"] = []any{responsesRecordTool("record")}
				b["tool_choice"] = "required"
			}), responsesToolCallPresent),
		mk("probe-tool-name-128", "POST /responses probe tool name length 128",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool(strings.Repeat("t", 128))}
			}), nil),
		mk("probe-tool-name-129", "POST /responses probe tool name length 129",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool(strings.Repeat("t", 129))}
			}), nil),
		mk("probe-tool-name-invalid", "POST /responses probe tool name invalid characters",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool("bad name!")}
			}), nil),
		mk("probe-tool-name-duplicate", "POST /responses probe duplicate tool names",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool("record"), responsesRecordTool("record")}
			}), nil),
		mk("probe-multi-tool", "POST /responses probe multiple tools",
			capWith(responsesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{responsesRecordTool("record"), responsesRecordTool("receipt")}
				b["tool_choice"] = "required"
			}), responsesToolCallPresent),
		mk("probe-reasoning-history-tools", "POST /responses probe reasoning history with tools",
			responsesReasoningHistoryBody(responsesToolPrompt, true, true), nil),
		mk("probe-reasoning-history-tools-missing", "POST /responses probe reasoning history missing item",
			responsesReasoningHistoryBody(responsesToolPrompt, true, false), nil),
		mk("probe-reasoning-history-no-tools", "POST /responses probe reasoning history without tools",
			responsesReasoningHistoryBody(responsesProbePrompt, false, true), nil),
		mk("probe-tool-history-continuation", "POST /responses probe tool history continuation",
			responsesToolHistoryContinuationBody, nil),
		mk("probe-custom-apply-patch", "POST /responses probe custom apply_patch tool",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["tools"] = []any{map[string]any{"type": "custom", "name": "apply_patch"}}
			}), nil),
		mk("probe-custom-unknown", "POST /responses probe unknown custom tool",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["tools"] = []any{map[string]any{"type": "custom", "name": "unsupported_custom"}}
			}), nil),
		mk("probe-builtin-web-search", "POST /responses probe builtin web_search tool",
			capWith(responsesProbePrompt, func(b map[string]any) {
				b["tools"] = []any{map[string]any{"type": "web_search"}}
			}), nil),

		// Protocol compatibility fields.
		mk("probe-compat-previous-response-id", "POST /responses probe previous_response_id",
			capWith(responsesProbePrompt, func(b map[string]any) { b["previous_response_id"] = "resp_nonexistent_probe" }), nil),
		mk("probe-compat-conversation", "POST /responses probe conversation",
			capWith(responsesProbePrompt, func(b map[string]any) { b["conversation"] = "conv_probe" }), nil),
		mk("probe-compat-metadata", "POST /responses probe metadata",
			capWith(responsesProbePrompt, func(b map[string]any) { b["metadata"] = map[string]any{"probe": "synthetic"} }), nil),
		mk("probe-compat-include", "POST /responses probe include",
			capWith(responsesProbePrompt, func(b map[string]any) { b["include"] = []any{"reasoning.encrypted_content"} }), nil),
		mk("probe-compat-prompt", "POST /responses probe prompt",
			capWith(responsesProbePrompt, func(b map[string]any) { b["prompt"] = map[string]any{"id": "pmpt_probe"} }), nil),
		mk("probe-compat-truncation", "POST /responses probe truncation",
			capWith(responsesProbePrompt, func(b map[string]any) { b["truncation"] = "auto" }), nil),
		mk("probe-compat-service-tier", "POST /responses probe service_tier",
			capWith(responsesProbePrompt, func(b map[string]any) { b["service_tier"] = "auto" }), nil),
		mk("probe-compat-safety-identifier", "POST /responses probe safety_identifier",
			capWith(responsesProbePrompt, func(b map[string]any) { b["safety_identifier"] = "synthetic" }), nil),
		mk("probe-compat-prompt-cache-key", "POST /responses probe prompt_cache_key",
			capWith(responsesProbePrompt, func(b map[string]any) { b["prompt_cache_key"] = "probe_cache_key" }), nil),
		mk("probe-compat-prompt-cache-retention", "POST /responses probe prompt_cache_retention",
			capWith(responsesProbePrompt, func(b map[string]any) { b["prompt_cache_retention"] = "24h" }), nil),
		mk("probe-compat-context-management", "POST /responses probe context_management",
			capWith(responsesProbePrompt, func(b map[string]any) { b["context_management"] = []any{} }), nil),
		mk("probe-compat-stream-options", "POST /responses probe stream_options",
			capWith(responsesProbePrompt, func(b map[string]any) { b["stream_options"] = map[string]any{"include_usage": true} }), nil),
		mk("probe-compat-parallel-tool-calls", "POST /responses probe parallel_tool_calls",
			capWith(responsesProbePrompt, func(b map[string]any) { b["parallel_tool_calls"] = false }), nil),
		mk("probe-compat-max-tool-calls", "POST /responses probe max_tool_calls",
			capWith(responsesProbePrompt, func(b map[string]any) { b["max_tool_calls"] = 1 }), nil),

		// User field bounds.
		mk("probe-user-512", "POST /responses probe user length 512",
			capWith(responsesProbePrompt, func(b map[string]any) { b["user"] = strings.Repeat("u", 512) }), nil),
		mk("probe-user-513", "POST /responses probe user length 513",
			capWith(responsesProbePrompt, func(b map[string]any) { b["user"] = strings.Repeat("u", 513) }), nil),
		mk("probe-user-invalid", "POST /responses probe user invalid characters",
			capWith(responsesProbePrompt, func(b map[string]any) { b["user"] = "bad user@id" }), nil),

		// Vision.
		mk("probe-image-png", "POST /responses probe inline PNG input_image",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("png"), "original"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-jpeg", "POST /responses probe inline JPEG input_image",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("jpeg"), "original"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-gif", "POST /responses probe inline GIF input_image",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("gif"), "original"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-webp", "POST /responses probe inline WebP input_image",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("webp"), "original"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-low", "POST /responses probe input_image detail=low",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("png"), "low"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-high", "POST /responses probe input_image detail=high",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("png"), "high"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-auto", "POST /responses probe input_image detail=auto",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("png"), "auto"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-detail-invalid", "POST /responses probe input_image detail=invalid_detail",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionImageDataURL("png"), "invalid_detail"))),
			nil),
		mk("probe-image-developer-role", "POST /responses probe input_image in developer message",
			responsesVisionBody([]any{map[string]any{"role": "developer", "content": []any{
				responsesInputTextBlock(cases.VisionSinglePrompt),
				responsesInputImageBlock(cases.VisionImageDataURL("png"), "original"),
			}}}), responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-mime-mismatch", "POST /responses probe PNG bytes declared as image/jpeg",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionPNGDeclaredAsJPEGDataURL(), "original"))),
			responsesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-missing-source", "POST /responses probe input_image without source",
			responsesVisionBody([]any{map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "input_image"},
			}}}), nil),
		mk("probe-image-two-sources", "POST /responses probe input_image with two sources",
			responsesVisionBody([]any{map[string]any{"role": "user", "content": []any{
				responsesInputTextBlock(cases.VisionSinglePrompt),
				map[string]any{
					"type":      "input_image",
					"image_url": cases.VisionImageDataURL("png"),
					"detail":    "original",
					"file_id":   "file-api-probe",
				},
			}}}), nil),
		mk("probe-two-images", "POST /responses probe two input_image blocks",
			responsesVisionBody(responsesVisionUser(cases.VisionTwoPrompt,
				responsesInputImageBlock(cases.VisionImageDataURL("png"), "original"),
				responsesInputImageBlock(cases.VisionImageDataURL("png"), "original"))),
			responsesImageAnswerOK(cases.VisionTwoImagesTotal)),
		mk("probe-image-corrupt", "POST /responses probe corrupt image data",
			responsesVisionBody(responsesVisionUser(cases.VisionSinglePrompt, responsesInputImageBlock(cases.VisionCorruptDataURL(), "original"))),
			nil),
		mk("probe-image-role-system", "POST /responses probe input_image in system message",
			responsesVisionBody([]any{
				map[string]any{"role": "system", "content": []any{
					responsesInputTextBlock(cases.VisionSinglePrompt),
					responsesInputImageBlock(cases.VisionImageDataURL("png"), "original"),
				}},
				map[string]any{"role": "user", "content": []any{responsesInputTextBlock("Reply with OK.")}},
			}), nil),
		mk("probe-image-role-assistant", "POST /responses probe input_image in assistant message",
			responsesVisionBody([]any{
				map[string]any{"role": "user", "content": []any{responsesInputTextBlock("Reply with OK.")}},
				map[string]any{"role": "assistant", "content": []any{
					responsesInputTextBlock(cases.VisionSinglePrompt),
					responsesInputImageBlock(cases.VisionImageDataURL("png"), "original"),
				}},
			}), nil),
	}
}
