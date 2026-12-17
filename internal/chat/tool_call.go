package chat

import (
	"context"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// ToolCallCase verifies the full tool loop: the endpoint accepts custom
// function tools, calls the tool with the requested arguments, and produces
// the final answer after the tool result is sent back with the real call ID.
type ToolCallCase struct {
	client *Client
}

func (c *ToolCallCase) ID() string                    { return "chat:tool-call" }
func (c *ToolCallCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *ToolCallCase) Name() string                  { return "tool-call" }
func (c *ToolCallCase) Desc() string {
	return "POST /v1/chat/completions supports custom function tools (tool_calls output and closure)"
}

func (c *ToolCallCase) Run(ctx context.Context, model string) *registry.CompatResult {
	req := &Request{
		Model:    model,
		Messages: []Message{{Role: "user", Content: cases.ToolClosurePrompt}},
		Tools: []Tool{{
			Type: "function",
			Function: ToolFunction{
				Name:        "get_weather",
				Description: "Get the weather for a location",
				Parameters: cases.MustJSON(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"location": map[string]any{"type": "string"},
					},
					"required": []string{"location"},
				}),
			},
		}},
	}
	res, err := c.client.Send(ctx, req)
	if err != nil {
		return cases.FailEx(chatExchanges(res), "request failed: %v", err)
	}
	exs := chatExchanges(res)
	if len(res.ToolCalls) != 1 {
		return cases.FailEx(exs, "expected exactly one tool call, got %d", len(res.ToolCalls))
	}
	call := res.ToolCalls[0]
	if call.Function.Name != "get_weather" {
		return cases.FailEx(exs, "unexpected tool call %q", call.Function.Name)
	}
	if call.ID == "" {
		return cases.FailEx(exs, "tool call id is empty")
	}
	if err := cases.CheckToolArgs([]byte(call.Function.Arguments)); err != nil {
		return cases.FailEx(exs, "%v", err)
	}
	closure := &Request{
		Model:      model,
		Tools:      req.Tools,
		ToolChoice: "none",
		Messages: []Message{
			{Role: "user", Content: cases.ToolClosurePrompt},
			{
				Role:             "assistant",
				Content:          res.Content,
				ReasoningContent: res.ReasoningContent,
				ToolCalls:        res.ToolCalls,
			},
			{Role: "tool", ToolCallID: call.ID, Content: cases.ToolReceipt},
		},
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
	return cases.PassEx(exs, "tool call arguments match; closure returned receipt")
}
