package chat

import (
	"context"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// weatherToolDefinition is the shared get_weather function tool fixture.
func weatherToolDefinition() Tool {
	return Tool{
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
	}
}

// MultiToolCase verifies that the endpoint can return two tool calls in one
// turn and accepts distinct tool results keyed by the real call IDs.
type MultiToolCase struct {
	client *Client
}

func (c *MultiToolCase) ID() string                    { return "chat:multi-tool" }
func (c *MultiToolCase) Name() string                  { return "multi-tool" }
func (c *MultiToolCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *MultiToolCase) Desc() string {
	return "POST /v1/chat/completions supports multiple tool calls with distinct results closure"
}

func (c *MultiToolCase) Run(ctx context.Context, model string) *registry.CompatResult {
	tools := []Tool{weatherToolDefinition()}
	req := &Request{
		Model:    model,
		Messages: []Message{{Role: "user", Content: cases.MultiToolPrompt}},
		Tools:    tools,
	}
	res, err := c.client.Send(ctx, req)
	exs := chatExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		return cases.FailEx(exs, "expected exactly two tool calls, got %d", len(res.ToolCalls))
	}
	ids := map[string]bool{}
	locations := map[string]bool{}
	for _, call := range res.ToolCalls {
		if call.Function.Name != "get_weather" {
			return cases.FailEx(exs, "unexpected tool call %q", call.Function.Name)
		}
		if call.ID == "" {
			return cases.FailEx(exs, "tool call id is empty")
		}
		if ids[call.ID] {
			return cases.FailEx(exs, "duplicate tool call id %q", call.ID)
		}
		ids[call.ID] = true
		loc, err := cases.ToolLocation([]byte(call.Function.Arguments))
		if err != nil {
			return cases.FailEx(exs, "%v", err)
		}
		if _, ok := cases.MultiToolReceipt(loc); !ok {
			return cases.FailEx(exs, "tool call locations include %q, want Shanghai and Beijing", loc)
		}
		locations[loc] = true
	}
	if !locations["Shanghai"] || !locations["Beijing"] {
		return cases.FailEx(exs, "tool call locations = %v, want Shanghai and Beijing", locations)
	}
	msgs := []Message{
		{Role: "user", Content: cases.MultiToolPrompt},
		{
			Role:             "assistant",
			Content:          res.Content,
			ReasoningContent: res.ReasoningContent,
			ToolCalls:        res.ToolCalls,
		},
	}
	for _, call := range res.ToolCalls {
		loc, _ := cases.ToolLocation([]byte(call.Function.Arguments))
		receipt, _ := cases.MultiToolReceipt(loc)
		msgs = append(msgs, Message{Role: "tool", ToolCallID: call.ID, Content: receipt})
	}
	closure := &Request{
		Model:      model,
		Messages:   msgs,
		Tools:      tools,
		ToolChoice: "none",
	}
	res2, err := c.client.Send(ctx, closure)
	exs = append(exs, chatExchanges(res2)...)
	if err != nil {
		return cases.FailEx(exs, "closure: request failed: %v", err)
	}
	if !cases.CheckMultiToolAnswer(res2.Content) {
		return cases.FailEx(exs, "final answer = %q, want both receipts %s and %s",
			res2.Content, cases.MultiToolReceiptShanghai, cases.MultiToolReceiptBeijing)
	}
	return cases.PassEx(exs, "two distinct tool calls closed with both receipts")
}
