package messages

import (
	"context"
	"encoding/json"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// ToolUseCase verifies the full tool loop: the endpoint accepts custom
// function tools, calls the tool with the requested arguments, and produces
// the final answer after the tool_result is sent back with the real tool_use
// ID.
type ToolUseCase struct {
	client *Client
}

func (c *ToolUseCase) ID() string                    { return "messages:tool-use" }
func (c *ToolUseCase) Name() string                  { return "tool-use" }
func (c *ToolUseCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *ToolUseCase) Desc() string {
	return "POST /v1/messages supports custom function tools (tool_use content block and closure)"
}

func (c *ToolUseCase) Run(ctx context.Context, model string) *registry.CompatResult {
	req := &Request{
		Model:     model,
		MaxTokens: 1024,
		Messages:  []Message{{Role: "user", Content: cases.ToolClosurePrompt}},
		Tools: []Tool{{
			Name:        "get_weather",
			Description: "Get the weather for a location",
			InputSchema: cases.MustJSON(map[string]any{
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
		return cases.FailEx(messagesExchanges(res), "request failed: %v", err)
	}
	exs := messagesExchanges(res)
	if len(res.ToolCalls) != 1 {
		return cases.FailEx(exs, "expected exactly one tool_use block, got %d", len(res.ToolCalls))
	}
	call := res.ToolCalls[0]
	if call.Name != "get_weather" {
		return cases.FailEx(exs, "unexpected tool use %q", call.Name)
	}
	if call.ID == "" {
		return cases.FailEx(exs, "tool_use id is empty")
	}
	if err := cases.CheckToolArgs(call.Input); err != nil {
		return cases.FailEx(exs, "%v", err)
	}
	toolResult := cases.MustJSON(map[string]any{
		"type":        "tool_result",
		"tool_use_id": call.ID,
		"content":     cases.ToolReceipt,
	})
	closure := &Request{
		Model:      model,
		MaxTokens:  1024,
		Tools:      req.Tools,
		ToolChoice: json.RawMessage(`{"type":"none"}`),
		Messages: []Message{
			{Role: "user", Content: cases.ToolClosurePrompt},
			{Role: "assistant", Content: res.Blocks},
			{Role: "user", Content: []json.RawMessage{toolResult}},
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
	return cases.PassEx(exs, "tool_use arguments match; closure returned receipt")
}
