package responses

import (
	"context"
	"encoding/json"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// ToolCallCase verifies the full tool loop: the endpoint accepts custom
// function tools, calls the tool with the requested arguments, and produces
// the final answer after the function_call_output is sent back with the real
// call ID.
type ToolCallCase struct {
	client *Client
}

func (c *ToolCallCase) ID() string                    { return "responses:tool-call" }
func (c *ToolCallCase) Name() string                  { return "tool-call" }
func (c *ToolCallCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *ToolCallCase) Desc() string {
	return "POST /responses supports custom function tools (function_call output and closure)"
}

func (c *ToolCallCase) Run(ctx context.Context, model string) *registry.CompatResult {
	req := &Request{
		Model: model,
		Input: cases.ToolClosurePrompt,
		Tools: []Tool{{
			Type:        "function",
			Name:        "get_weather",
			Description: "Get the weather for a location",
			Parameters: cases.MustJSON(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"location": map[string]any{"type": "string"},
				},
				"required": []string{"location"},
			}),
		}},
	}
	res, err := c.client.Send(ctx, req)
	if err != nil {
		return cases.FailEx(responsesExchanges(res), "request failed: %v", err)
	}
	exs := responsesExchanges(res)
	if len(res.ToolCalls) != 1 {
		return cases.FailEx(exs, "expected exactly one function_call, got %d", len(res.ToolCalls))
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
		Tools:      req.Tools,
		ToolChoice: "none",
	}
	res2, err := c.client.Send(ctx, closure)
	if res2 != nil {
		exs = append(exs, res2.Exchange)
	}
	if err != nil {
		return cases.FailEx(exs, "closure: request failed: %v", err)
	}
	if strings.TrimSpace(res2.Content) != cases.ToolReceipt {
		return cases.FailEx(exs, "closure: answer = %q, want %q", res2.Content, cases.ToolReceipt)
	}
	return cases.PassEx(exs, "function call arguments match; closure returned receipt")
}
