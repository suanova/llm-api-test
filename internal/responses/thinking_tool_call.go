package responses

import (
	"context"
	"encoding/json"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// ThinkingToolCallCase verifies the full reasoning-mode function call loop:
// the first response carries a reasoning item with the function call, the
// closure replays that reasoning history, and the final answer is the receipt.
type ThinkingToolCallCase struct {
	client *Client
}

func (c *ThinkingToolCallCase) ID() string                    { return "responses:thinking-tool-call" }
func (c *ThinkingToolCallCase) Name() string                  { return "thinking-tool-call" }
func (c *ThinkingToolCallCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *ThinkingToolCallCase) Desc() string {
	return "POST /responses supports reasoning mode with function call history closure"
}

func hasReasoningOutputItem(items []json.RawMessage) bool {
	for _, item := range items {
		var it struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(item, &it) == nil && it.Type == "reasoning" {
			return true
		}
	}
	return false
}

func (c *ThinkingToolCallCase) Run(ctx context.Context, model string) *registry.CompatResult {
	tools := []Tool{weatherToolDefinition()}
	req := &Request{
		Model:      model,
		Input:      cases.ToolClosurePrompt,
		Tools:      tools,
		ToolChoice: "required",
		Reasoning:  &Reasoning{Effort: "high"},
	}
	res, err := c.client.Send(ctx, req)
	exs := responsesExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		return cases.FailEx(exs, "expected exactly one function call, got %d", len(res.ToolCalls))
	}
	call := res.ToolCalls[0]
	if call.Name != "get_weather" {
		return cases.FailEx(exs, "unexpected function call %q", call.Name)
	}
	if call.CallID == "" {
		return cases.FailEx(exs, "function call id is empty")
	}
	if err := cases.CheckToolArgs([]byte(call.Arguments)); err != nil {
		return cases.FailEx(exs, "%v", err)
	}
	if !hasReasoningOutputItem(res.OutputItems) {
		return cases.FailEx(exs, "no reasoning item in reasoning mode response")
	}
	input := make([]json.RawMessage, 0, len(res.OutputItems)+2)
	input = append(input, cases.MustJSON(map[string]any{"role": "user", "content": cases.ToolClosurePrompt}))
	input = append(input, res.OutputItems...)
	input = append(input, cases.MustJSON(map[string]any{
		"type":    "function_call_output",
		"call_id": call.CallID,
		"output":  cases.ToolReceipt,
	}))
	closure := &Request{
		Model:      model,
		Input:      input,
		Tools:      tools,
		ToolChoice: "none",
		Reasoning:  &Reasoning{Effort: "high"},
	}
	res2, err := c.client.Send(ctx, closure)
	exs = append(exs, responsesExchanges(res2)...)
	if err != nil {
		return cases.FailEx(exs, "closure: request failed: %v", err)
	}
	if strings.TrimSpace(res2.Content) != cases.ToolReceipt {
		return cases.FailEx(exs, "closure: answer = %q, want %q", res2.Content, cases.ToolReceipt)
	}
	return cases.PassEx(exs, "reasoning response carried a reasoning item; closure returned receipt")
}
