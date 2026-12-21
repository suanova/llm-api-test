package chat

import (
	"context"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// ThinkingToolCallCase verifies the full thinking-mode tool loop: the first
// response carries reasoning_content with the tool call, the closure replays
// that reasoning history, and the final answer is the tool receipt.
type ThinkingToolCallCase struct {
	client *Client
}

func (c *ThinkingToolCallCase) ID() string   { return "chat:thinking-tool-call" }
func (c *ThinkingToolCallCase) Name() string { return "thinking-tool-call" }
func (c *ThinkingToolCallCase) Intent() registry.CompatIntent {
	return registry.IntentPositive
}
func (c *ThinkingToolCallCase) Desc() string {
	return "POST /v1/chat/completions supports thinking mode with tool history closure"
}

func (c *ThinkingToolCallCase) Run(ctx context.Context, model string) *registry.CompatResult {
	tools := []Tool{weatherToolDefinition()}
	req := &Request{
		Model:      model,
		Messages:   []Message{{Role: "user", Content: cases.ToolClosurePrompt}},
		Tools:      tools,
		ToolChoice: "required",
		Thinking:   &Thinking{Type: "enabled"},
	}
	res, err := c.client.Send(ctx, req)
	exs := chatExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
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
	if res.ReasoningContent == "" {
		return cases.FailEx(exs, "no reasoning_content in thinking mode response")
	}
	closure := &Request{
		Model:      model,
		Tools:      tools,
		ToolChoice: "none",
		Thinking:   &Thinking{Type: "enabled"},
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
	exs = append(exs, chatExchanges(res2)...)
	if err != nil {
		return cases.FailEx(exs, "closure: request failed: %v", err)
	}
	if strings.TrimSpace(res2.Content) != cases.ToolReceipt {
		return cases.FailEx(exs, "closure: answer = %q, want %q", res2.Content, cases.ToolReceipt)
	}
	return cases.PassEx(exs, "thinking response carried reasoning_content; closure returned receipt")
}
