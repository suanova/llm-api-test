package messages

import (
	"context"
	"encoding/json"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// ThinkingToolUseCase verifies the full thinking-mode tool loop: the first
// response carries a thinking block with the tool_use block, the closure
// replays that thinking history, and the final answer is the tool receipt.
type ThinkingToolUseCase struct {
	client *Client
}

func (c *ThinkingToolUseCase) ID() string                    { return "messages:thinking-tool-use" }
func (c *ThinkingToolUseCase) Name() string                  { return "thinking-tool-use" }
func (c *ThinkingToolUseCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *ThinkingToolUseCase) Desc() string {
	return "POST /v1/messages supports thinking blocks with tool history closure"
}

func hasThinkingBlock(blocks []json.RawMessage) bool {
	for _, block := range blocks {
		var b struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(block, &b) == nil && b.Type == "thinking" {
			return true
		}
	}
	return false
}

func (c *ThinkingToolUseCase) Run(ctx context.Context, model string) *registry.CompatResult {
	tools := []Tool{weatherToolDefinition()}
	req := &Request{
		Model:      model,
		MaxTokens:  4096,
		Messages:   []Message{{Role: "user", Content: cases.ToolClosurePrompt}},
		Tools:      tools,
		ToolChoice: json.RawMessage(`{"type":"any"}`),
		Thinking:   &Thinking{Type: "enabled"},
	}
	res, err := c.client.Send(ctx, req)
	exs := messagesExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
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
	if !hasThinkingBlock(res.Blocks) {
		return cases.FailEx(exs, "no thinking block in thinking mode response")
	}
	toolResult := cases.MustJSON(map[string]any{
		"type":        "tool_result",
		"tool_use_id": call.ID,
		"content":     cases.ToolReceipt,
	})
	closure := &Request{
		Model:      model,
		MaxTokens:  4096,
		Tools:      tools,
		ToolChoice: json.RawMessage(`{"type":"none"}`),
		Thinking:   &Thinking{Type: "enabled"},
		Messages: []Message{
			{Role: "user", Content: cases.ToolClosurePrompt},
			{Role: "assistant", Content: res.Blocks},
			{Role: "user", Content: []json.RawMessage{toolResult}},
		},
	}
	res2, err := c.client.Send(ctx, closure)
	exs = append(exs, messagesExchanges(res2)...)
	if err != nil {
		return cases.FailEx(exs, "closure: request failed: %v", err)
	}
	if strings.TrimSpace(res2.Content) != cases.ToolReceipt {
		return cases.FailEx(exs, "closure: answer = %q, want %q", res2.Content, cases.ToolReceipt)
	}
	return cases.PassEx(exs, "thinking response carried a thinking block; closure returned receipt")
}
