package messages

import (
	"context"
	"encoding/json"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// weatherToolDefinition is the shared get_weather function tool fixture.
func weatherToolDefinition() Tool {
	return Tool{
		Name:        "get_weather",
		Description: "Get the weather for a location",
		InputSchema: cases.MustJSON(map[string]any{
			"type": "object",
			"properties": map[string]any{
				"location": map[string]any{"type": "string"},
			},
			"required": []string{"location"},
		}),
	}
}

// MultiToolCase verifies that the endpoint can return two tool_use blocks in
// one turn and accepts distinct tool_result blocks keyed by the real IDs.
type MultiToolCase struct {
	client *Client
}

func (c *MultiToolCase) ID() string                    { return "messages:multi-tool" }
func (c *MultiToolCase) Name() string                  { return "multi-tool" }
func (c *MultiToolCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *MultiToolCase) Desc() string {
	return "POST /v1/messages supports multiple tool_use blocks with distinct results closure"
}

func (c *MultiToolCase) Run(ctx context.Context, model string) *registry.CompatResult {
	tools := []Tool{weatherToolDefinition()}
	req := &Request{
		Model:     model,
		MaxTokens: 1024,
		Messages:  []Message{{Role: "user", Content: cases.MultiToolPrompt}},
		Tools:     tools,
	}
	res, err := c.client.Send(ctx, req)
	exs := messagesExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		return cases.FailEx(exs, "expected exactly two tool_use blocks, got %d", len(res.ToolCalls))
	}
	ids := map[string]bool{}
	locations := map[string]bool{}
	for _, call := range res.ToolCalls {
		if call.Name != "get_weather" {
			return cases.FailEx(exs, "unexpected tool use %q", call.Name)
		}
		if call.ID == "" {
			return cases.FailEx(exs, "tool_use id is empty")
		}
		if ids[call.ID] {
			return cases.FailEx(exs, "duplicate tool_use id %q", call.ID)
		}
		ids[call.ID] = true
		loc, err := cases.ToolLocation(call.Input)
		if err != nil {
			return cases.FailEx(exs, "%v", err)
		}
		if _, ok := cases.MultiToolReceipt(loc); !ok {
			return cases.FailEx(exs, "tool_use locations include %q, want Shanghai and Beijing", loc)
		}
		locations[loc] = true
	}
	if !locations["Shanghai"] || !locations["Beijing"] {
		return cases.FailEx(exs, "tool_use locations = %v, want Shanghai and Beijing", locations)
	}
	toolResults := make([]json.RawMessage, 0, len(res.ToolCalls))
	for _, call := range res.ToolCalls {
		loc, _ := cases.ToolLocation(call.Input)
		receipt, _ := cases.MultiToolReceipt(loc)
		toolResults = append(toolResults, cases.MustJSON(map[string]any{
			"type":        "tool_result",
			"tool_use_id": call.ID,
			"content":     receipt,
		}))
	}
	closure := &Request{
		Model:      model,
		MaxTokens:  1024,
		Tools:      tools,
		ToolChoice: json.RawMessage(`{"type":"none"}`),
		Messages: []Message{
			{Role: "user", Content: cases.MultiToolPrompt},
			{Role: "assistant", Content: res.Blocks},
			{Role: "user", Content: toolResults},
		},
	}
	res2, err := c.client.Send(ctx, closure)
	exs = append(exs, messagesExchanges(res2)...)
	if err != nil {
		return cases.FailEx(exs, "closure: request failed: %v", err)
	}
	if !cases.CheckMultiToolAnswer(res2.Content) {
		return cases.FailEx(exs, "final answer = %q, want both receipts %s and %s",
			res2.Content, cases.MultiToolReceiptShanghai, cases.MultiToolReceiptBeijing)
	}
	return cases.PassEx(exs, "two distinct tool_use blocks closed with both receipts")
}
