package messages

import (
	"context"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// TruncationCase verifies that an output budget shorter than the requested
// answer ends with stop_reason "max_tokens".
type TruncationCase struct {
	client *Client
}

func (c *TruncationCase) ID() string                    { return "messages:truncation" }
func (c *TruncationCase) Name() string                  { return "truncation" }
func (c *TruncationCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *TruncationCase) Desc() string {
	return "POST /v1/messages reports stop_reason=max_tokens when output is truncated"
}

func (c *TruncationCase) Run(ctx context.Context, model string) *registry.CompatResult {
	req := &Request{
		Model:     model,
		MaxTokens: cases.TruncationMaxTokens,
		Messages:  []Message{{Role: "user", Content: cases.TruncationPrompt}},
	}
	res, err := c.client.Send(ctx, req)
	exs := messagesExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if res.Finish != "max_tokens" {
		return cases.FailEx(exs, "stop_reason = %q, want max_tokens", res.Finish)
	}
	return cases.PassEx(exs, "truncated output ends with stop_reason=max_tokens")
}
