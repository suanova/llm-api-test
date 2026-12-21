package chat

import (
	"context"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// TruncationCase verifies that an output budget shorter than the requested
// answer ends the stream with finish_reason "length".
type TruncationCase struct {
	client *Client
}

func (c *TruncationCase) ID() string                    { return "chat:truncation" }
func (c *TruncationCase) Name() string                  { return "truncation" }
func (c *TruncationCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *TruncationCase) Desc() string {
	return "POST /v1/chat/completions reports finish_reason=length when output is truncated"
}

func (c *TruncationCase) Run(ctx context.Context, model string) *registry.CompatResult {
	maxTokens := cases.TruncationMaxTokens
	req := &Request{
		Model:     model,
		Messages:  []Message{{Role: "user", Content: cases.TruncationPrompt}},
		MaxTokens: &maxTokens,
	}
	res, err := c.client.Send(ctx, req)
	exs := chatExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if res.Finish != "length" {
		return cases.FailEx(exs, "finish_reason = %q, want length", res.Finish)
	}
	return cases.PassEx(exs, "truncated output ends with finish_reason=length")
}
