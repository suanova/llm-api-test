package responses

import (
	"context"
	"encoding/json"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// weatherToolDefinition is the shared get_weather function tool fixture.
func weatherToolDefinition() Tool {
	return Tool{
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
	}
}

// MultiToolCase verifies that the endpoint can return two function calls in
// one turn and accepts distinct function_call_output results by call ID.
type MultiToolCase struct {
	client *Client
}

func (c *MultiToolCase) ID() string                    { return "responses:multi-tool" }
func (c *MultiToolCase) Name() string                  { return "multi-tool" }
func (c *MultiToolCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *MultiToolCase) Desc() string {
	return "POST /responses supports multiple function calls with distinct results closure"
}

func (c *MultiToolCase) Run(ctx context.Context, model string) *registry.CompatResult {
	tools := []Tool{weatherToolDefinition()}
	req := &Request{
		Model: model,
		Input: cases.MultiToolPrompt,
		Tools: tools,
	}
	res, err := c.client.Send(ctx, req)
	exs := responsesExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if len(res.ToolCalls) != 2 {
		return cases.FailEx(exs, "expected exactly two function calls, got %d", len(res.ToolCalls))
	}
	ids := map[string]bool{}
	locations := map[string]bool{}
	for _, call := range res.ToolCalls {
		if call.Name != "get_weather" {
			return cases.FailEx(exs, "unexpected function call %q", call.Name)
		}
		if call.CallID == "" {
			return cases.FailEx(exs, "function call id is empty")
		}
		if ids[call.CallID] {
			return cases.FailEx(exs, "duplicate function call id %q", call.CallID)
		}
		ids[call.CallID] = true
		loc, err := cases.ToolLocation([]byte(call.Arguments))
		if err != nil {
			return cases.FailEx(exs, "%v", err)
		}
		if _, ok := cases.MultiToolReceipt(loc); !ok {
			return cases.FailEx(exs, "function call locations include %q, want Shanghai and Beijing", loc)
		}
		locations[loc] = true
	}
	if !locations["Shanghai"] || !locations["Beijing"] {
		return cases.FailEx(exs, "function call locations = %v, want Shanghai and Beijing", locations)
	}
	input := make([]json.RawMessage, 0, len(res.OutputItems)+3)
	input = append(input, cases.MustJSON(map[string]any{"role": "user", "content": cases.MultiToolPrompt}))
	input = append(input, res.OutputItems...)
	for _, call := range res.ToolCalls {
		loc, _ := cases.ToolLocation([]byte(call.Arguments))
		receipt, _ := cases.MultiToolReceipt(loc)
		input = append(input, cases.MustJSON(map[string]any{
			"type":    "function_call_output",
			"call_id": call.CallID,
			"output":  receipt,
		}))
	}
	closure := &Request{
		Model:      model,
		Input:      input,
		Tools:      tools,
		ToolChoice: "none",
	}
	res2, err := c.client.Send(ctx, closure)
	exs = append(exs, responsesExchanges(res2)...)
	if err != nil {
		return cases.FailEx(exs, "closure: request failed: %v", err)
	}
	if !cases.CheckMultiToolAnswer(res2.Content) {
		return cases.FailEx(exs, "final answer = %q, want both receipts %s and %s",
			res2.Content, cases.MultiToolReceiptShanghai, cases.MultiToolReceiptBeijing)
	}
	return cases.PassEx(exs, "two distinct function calls closed with both receipts")
}
