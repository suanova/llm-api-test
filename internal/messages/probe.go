package messages

import (
	"context"
	"encoding/json"
	"fmt"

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

// probeStopItems returns n synthetic stop strings.
func probeStopItems(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("stop_%d", i)
	}
	return out
}

const (
	messagesProbePrompt = "Reply with exactly: OK"
	messagesToolPrompt  = "Call the record tool with code=probe, count=1, ok=true."
)

// messagesCapabilityBody is the minimal request used by capability probes.
func messagesCapabilityBody(model, prompt string) map[string]any {
	return map[string]any{
		"model":      model,
		"max_tokens": 256,
		"messages": []any{
			map[string]any{"role": "user", "content": prompt},
		},
		"thinking": map[string]any{"type": "disabled"},
	}
}

// messagesReasoningPresent records whether a 2xx response carried a thinking
// content block.
func messagesReasoningPresent(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	for _, block := range res.Blocks {
		var b struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(block, &b) == nil && b.Type == "thinking" {
			v = "true"
			break
		}
	}
	return map[string]string{"reasoning_present": v}
}

// messagesReasoningBudgetFacts records thinking presence and whether a small
// output budget ended with stop_reason=max_tokens.
func messagesReasoningBudgetFacts(res *Result) map[string]string {
	facts := messagesReasoningPresent(res)
	if facts == nil {
		return nil
	}
	exhausted := "false"
	if res.Finish == "max_tokens" {
		exhausted = "true"
	}
	facts["budget_exhausted"] = exhausted
	return facts
}

// messagesToolCallPresent records tool_use presence on a 2xx response.
func messagesToolCallPresent(res *Result) map[string]string {
	if res == nil || res.Exchange.HTTPStatus < 200 || res.Exchange.HTTPStatus >= 300 {
		return nil
	}
	v := "false"
	if len(res.ToolCalls) > 0 {
		v = "true"
	}
	return map[string]string{"tool_call_present": v}
}

// messagesRecordTool builds a fresh tool fixture with the given name.
func messagesRecordTool(name string) map[string]any {
	return map[string]any{
		"name":        name,
		"description": "Record the supplied values and return a receipt.",
		"input_schema": map[string]any{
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

// messagesWeatherTool builds the get_weather tool fixture.
func messagesWeatherTool() map[string]any {
	return map[string]any{
		"name":        "get_weather",
		"description": "Get the weather for a location",
		"input_schema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"location": map[string]any{"type": "string"},
			},
			"required": []any{"location"},
		},
	}
}

func messagesTextBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func messagesImageBlock(mediaType, data string) map[string]any {
	return map[string]any{
		"type": "image",
		"source": map[string]any{
			"type":       "base64",
			"media_type": mediaType,
			"data":       data,
		},
	}
}

func messagesVisionBody(messages []any) func(string) map[string]any {
	return func(model string) map[string]any {
		b := messagesCapabilityBody(model, "")
		b["messages"] = messages
		return b
	}
}

// messagesVisionUser builds a single user message with a text prompt followed
// by the supplied content blocks.
func messagesVisionUser(prompt string, blocks ...any) []any {
	content := []any{messagesTextBlock(prompt)}
	content = append(content, blocks...)
	return []any{map[string]any{"role": "user", "content": content}}
}

func messagesImageAnswerOK(want int) func(*Result) map[string]string {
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

// messagesReasoningHistoryBody builds a multi-turn thinking history probe
// body. With tools the last message is a tool_result and the assistant
// tool_use history carries a thinking block when withReasoning is true;
// without tools a plain assistant turn carries thinking plus text.
func messagesReasoningHistoryBody(prompt string, withTools, withReasoning bool) func(string) map[string]any {
	return func(model string) map[string]any {
		thinkingBlock := map[string]any{
			"type":      "thinking",
			"thinking":  "I will reply OK.",
			"signature": "00000000-0000-4000-8000-000000000001",
		}
		if !withTools {
			blocks := []any{}
			if withReasoning {
				blocks = append(blocks, thinkingBlock)
			}
			blocks = append(blocks, map[string]any{"type": "text", "text": "OK"})
			return map[string]any{
				"model":      model,
				"max_tokens": 256,
				"messages": []any{
					map[string]any{"role": "user", "content": prompt},
					map[string]any{"role": "assistant", "content": blocks},
					map[string]any{"role": "user", "content": prompt},
				},
				"thinking": map[string]any{"type": "enabled"},
			}
		}
		blocks := []any{}
		if withReasoning {
			blocks = append(blocks, thinkingBlock)
		}
		blocks = append(blocks, map[string]any{
			"type":  "tool_use",
			"id":    "call_probe_1",
			"name":  "record",
			"input": map[string]any{"code": "probe", "count": 1, "ok": true},
		})
		return map[string]any{
			"model":      model,
			"max_tokens": 256,
			"messages": []any{
				map[string]any{"role": "user", "content": prompt},
				map[string]any{"role": "assistant", "content": blocks},
				map[string]any{"role": "user", "content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "call_probe_1", "content": `{"receipt":"R1"}`},
				}},
			},
			"thinking": map[string]any{"type": "enabled"},
			"tools":    []any{messagesRecordTool("record")},
		}
	}
}

// messagesToolHistoryContinuationBody builds a history with a completed tool
// exchange in the middle, followed by another assistant/user turn.
func messagesToolHistoryContinuationBody(model string) map[string]any {
	return map[string]any{
		"model":      model,
		"max_tokens": 256,
		"messages": []any{
			map[string]any{"role": "user", "content": "What is the weather in Shanghai?"},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "tool_use", "id": "call_hist_1", "name": "get_weather", "input": map[string]any{"location": "Shanghai"}},
			}},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "call_hist_1", "content": `{"temperature_c":21}`},
			}},
			map[string]any{"role": "assistant", "content": "It is 21C in Shanghai."},
			map[string]any{"role": "user", "content": "Reply with exactly: OK"},
		},
		"thinking": map[string]any{"type": "disabled"},
		"tools":    []any{messagesWeatherTool()},
	}
}

// probeCases are the sampling and capability probes for the messages format.
func probeCases(client *Client, prof *profile.Profile) []registry.CompatCase {
	base := messagesBaseBody
	with := func(key string, val any) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b[key] = val
			return b
		}
	}
	mk := func(name, desc string, body func(string) map[string]any, facts func(*Result) map[string]string) registry.CompatCase {
		return &probeCase{client: client, profile: prof, id: "messages:" + name, name: name, desc: desc, body: body, facts: facts}
	}
	capWith := func(prompt string, patch func(map[string]any)) func(string) map[string]any {
		return func(model string) map[string]any {
			b := messagesCapabilityBody(model, prompt)
			patch(b)
			return b
		}
	}
	thinkingEnabled := func(b map[string]any) {
		b["thinking"] = map[string]any{"type": "enabled"}
	}
	return []registry.CompatCase{
		mk("probe-temperature-0", "POST /v1/messages probe temperature=0", with("temperature", 0), nil),
		mk("probe-temperature-1", "POST /v1/messages probe temperature=1", with("temperature", 1), nil),
		mk("probe-temperature-below", "POST /v1/messages probe temperature=-0.1", with("temperature", -0.1), nil),
		mk("probe-temperature-1-1", "POST /v1/messages probe temperature=1.1", with("temperature", 1.1), nil),
		mk("probe-temperature-2", "POST /v1/messages probe temperature=2", with("temperature", 2), nil),
		mk("probe-temperature-above", "POST /v1/messages probe temperature=2.1", with("temperature", 2.1), nil),
		mk("probe-top_p-0", "POST /v1/messages probe top_p=0", with("top_p", 0), nil),
		mk("probe-top_p-1", "POST /v1/messages probe top_p=1", with("top_p", 1), nil),
		mk("probe-top_p-above", "POST /v1/messages probe top_p=1.1", with("top_p", 1.1), nil),
		mk("probe-top_p-0.5", "POST /v1/messages probe top_p=0.5", with("top_p", 0.5), nil),
		mk("probe-stop-16", "POST /v1/messages probe stop_sequences list of 16", with("stop_sequences", probeStopItems(16)), nil),
		mk("probe-stop-17", "POST /v1/messages probe stop_sequences list of 17", with("stop_sequences", probeStopItems(17)), nil),
		mk("probe-stop-1", "POST /v1/messages probe stop_sequences list of 1", with("stop_sequences", []any{"STOP"}), nil),
		mk("probe-max-tokens-0", "POST /v1/messages probe max_tokens=0", with("max_tokens", 0), nil),

		// Thinking / effort.
		mk("probe-thinking-disabled", "POST /v1/messages probe thinking disabled",
			capWith(messagesProbePrompt, func(b map[string]any) {
				b["thinking"] = map[string]any{"type": "disabled"}
			}), messagesReasoningPresent),
		mk("probe-thinking-enabled", "POST /v1/messages probe thinking enabled",
			capWith(messagesProbePrompt, thinkingEnabled), messagesReasoningPresent),
		mk("probe-thinking-default", "POST /v1/messages probe default thinking",
			capWith(messagesProbePrompt, func(b map[string]any) { delete(b, "thinking") }), messagesReasoningPresent),
		mk("probe-thinking-budget-ignored", "POST /v1/messages probe thinking budget_tokens=1",
			capWith(messagesProbePrompt, func(b map[string]any) {
				b["thinking"] = map[string]any{"type": "enabled", "budget_tokens": 1}
			}), messagesReasoningPresent),
		mk("probe-thinking-budget", "POST /v1/messages probe thinking with a small output budget",
			capWith(cases.TruncationPrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["max_tokens"] = cases.TruncationMaxTokens
			}), messagesReasoningBudgetFacts),
		mk("probe-output-config-effort-low", "POST /v1/messages probe output_config.effort=low",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "low"}
			}), messagesReasoningPresent),
		mk("probe-output-config-effort-high", "POST /v1/messages probe output_config.effort=high",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "high"}
			}), messagesReasoningPresent),
		mk("probe-output-config-effort-max", "POST /v1/messages probe output_config.effort=max",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "max"}
			}), messagesReasoningPresent),
		mk("probe-output-config-effort-minimal", "POST /v1/messages probe output_config.effort=minimal",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "minimal"}
			}), messagesReasoningPresent),
		mk("probe-output-config-effort-medium", "POST /v1/messages probe output_config.effort=medium",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "medium"}
			}), messagesReasoningPresent),
		mk("probe-output-config-effort-xhigh", "POST /v1/messages probe output_config.effort=xhigh",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "xhigh"}
			}), messagesReasoningPresent),
		mk("probe-output-config-effort-ultra", "POST /v1/messages probe output_config.effort=ultra",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "ultra"}
			}), messagesReasoningPresent),
		mk("probe-output-config-effort-invalid", "POST /v1/messages probe output_config.effort=invalid_effort",
			capWith(messagesProbePrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["output_config"] = map[string]any{"effort": "invalid_effort"}
			}), nil),

		// Tools.
		mk("probe-tool-choice-none", "POST /v1/messages probe tool_choice=none",
			capWith(messagesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{messagesRecordTool("record")}
				b["tool_choice"] = map[string]any{"type": "none"}
			}), messagesToolCallPresent),
		mk("probe-tool-choice-any", "POST /v1/messages probe tool_choice=any",
			capWith(messagesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{messagesRecordTool("record")}
				b["tool_choice"] = map[string]any{"type": "any"}
			}), messagesToolCallPresent),
		mk("probe-tool-choice-named", "POST /v1/messages probe tool_choice=tool record",
			capWith(messagesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{messagesRecordTool("record")}
				b["tool_choice"] = map[string]any{"type": "tool", "name": "record"}
			}), messagesToolCallPresent),
		mk("probe-tool-disable-parallel", "POST /v1/messages probe disable_parallel_tool_use",
			capWith(messagesToolPrompt, func(b map[string]any) {
				b["tools"] = []any{messagesRecordTool("record")}
				b["tool_choice"] = map[string]any{"type": "auto", "disable_parallel_tool_use": true}
			}), nil),
		mk("probe-tool-cache-control", "POST /v1/messages probe tool cache_control",
			capWith(messagesProbePrompt, func(b map[string]any) {
				tool := messagesRecordTool("record")
				tool["cache_control"] = map[string]any{"type": "ephemeral"}
				b["tools"] = []any{tool}
			}), nil),
		mk("probe-tool-thinking-any", "POST /v1/messages probe thinking with any tool",
			capWith(messagesToolPrompt, func(b map[string]any) {
				thinkingEnabled(b)
				b["tools"] = []any{messagesRecordTool("record")}
				b["tool_choice"] = map[string]any{"type": "any"}
			}), messagesToolCallPresent),
		mk("probe-reasoning-history-tools", "POST /v1/messages probe thinking history with tools",
			messagesReasoningHistoryBody(messagesToolPrompt, true, true), nil),
		mk("probe-reasoning-history-tools-missing", "POST /v1/messages probe thinking history missing block",
			messagesReasoningHistoryBody(messagesToolPrompt, true, false), nil),
		mk("probe-reasoning-history-no-tools", "POST /v1/messages probe thinking history without tools",
			messagesReasoningHistoryBody(messagesProbePrompt, false, true), nil),
		mk("probe-tool-history-continuation", "POST /v1/messages probe tool history continuation",
			messagesToolHistoryContinuationBody, nil),

		// Protocol compatibility fields.
		mk("probe-compat-container", "POST /v1/messages probe container",
			capWith(messagesProbePrompt, func(b map[string]any) { b["container"] = "probe" }), nil),
		mk("probe-compat-mcp-servers", "POST /v1/messages probe mcp_servers",
			capWith(messagesProbePrompt, func(b map[string]any) { b["mcp_servers"] = []any{} }), nil),
		mk("probe-compat-service-tier", "POST /v1/messages probe service_tier",
			capWith(messagesProbePrompt, func(b map[string]any) { b["service_tier"] = "auto" }), nil),
		mk("probe-compat-top-k", "POST /v1/messages probe top_k=3",
			capWith(messagesProbePrompt, func(b map[string]any) { b["top_k"] = 3 }), nil),
		mk("probe-compat-metadata-user-id", "POST /v1/messages probe metadata.user_id",
			capWith(messagesProbePrompt, func(b map[string]any) { b["metadata"] = map[string]any{"user_id": "probe"} }), nil),
		mk("probe-compat-metadata-user-id-invalid", "POST /v1/messages probe metadata.user_id invalid",
			capWith(messagesProbePrompt, func(b map[string]any) { b["metadata"] = map[string]any{"user_id": "bad user@id"} }), nil),
		mk("probe-compat-metadata-other", "POST /v1/messages probe metadata other key",
			capWith(messagesProbePrompt, func(b map[string]any) { b["metadata"] = map[string]any{"other": "probe"} }), nil),

		// Output budget.
		mk("probe-max-tokens-below", "POST /v1/messages probe max_tokens=-1",
			capWith(messagesProbePrompt, func(b map[string]any) { b["max_tokens"] = -1 }), nil),
		mk("probe-stream-invalid", "POST /v1/messages probe invalid stream type", with("stream", "invalid"), nil),

		// Vision.
		mk("probe-image-png", "POST /v1/messages probe inline PNG image",
			messagesVisionBody(messagesVisionUser(cases.VisionSinglePrompt, messagesImageBlock("image/png", cases.VisionImageBase64("png")))),
			messagesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-jpeg", "POST /v1/messages probe inline JPEG image",
			messagesVisionBody(messagesVisionUser(cases.VisionSinglePrompt, messagesImageBlock("image/jpeg", cases.VisionImageBase64("jpeg")))),
			messagesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-gif", "POST /v1/messages probe inline GIF image",
			messagesVisionBody(messagesVisionUser(cases.VisionSinglePrompt, messagesImageBlock("image/gif", cases.VisionImageBase64("gif")))),
			messagesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-webp", "POST /v1/messages probe inline WebP image",
			messagesVisionBody(messagesVisionUser(cases.VisionSinglePrompt, messagesImageBlock("image/webp", cases.VisionImageBase64("webp")))),
			messagesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-image-mime-mismatch", "POST /v1/messages probe PNG bytes declared as image/jpeg",
			messagesVisionBody(messagesVisionUser(cases.VisionSinglePrompt, messagesImageBlock("image/jpeg", cases.VisionImageBase64("png")))),
			messagesImageAnswerOK(cases.VisionRedSquares)),
		mk("probe-two-images", "POST /v1/messages probe two inline images",
			messagesVisionBody(messagesVisionUser(cases.VisionTwoPrompt,
				messagesImageBlock("image/png", cases.VisionImageBase64("png")),
				messagesImageBlock("image/png", cases.VisionImageBase64("png")))),
			messagesImageAnswerOK(cases.VisionTwoImagesTotal)),
		mk("probe-image-corrupt", "POST /v1/messages probe corrupt image data",
			messagesVisionBody(messagesVisionUser(cases.VisionSinglePrompt, messagesImageBlock("image/png", "not-valid-base64!!!"))),
			nil),
		mk("probe-image-role-system", "POST /v1/messages probe image in system message",
			messagesVisionBody([]any{
				map[string]any{"role": "system", "content": []any{
					messagesTextBlock(cases.VisionSinglePrompt),
					messagesImageBlock("image/png", cases.VisionImageBase64("png")),
				}},
				map[string]any{"role": "user", "content": "Reply with OK."},
			}), nil),
		mk("probe-image-role-assistant", "POST /v1/messages probe image in assistant message",
			messagesVisionBody([]any{
				map[string]any{"role": "user", "content": "Reply with OK."},
				map[string]any{"role": "assistant", "content": []any{
					messagesTextBlock(cases.VisionSinglePrompt),
					messagesImageBlock("image/png", cases.VisionImageBase64("png")),
				}},
			}), nil),
	}
}
