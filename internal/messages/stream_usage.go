package messages

import (
	"context"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// StreamUsageCase verifies that a tiny request ends with the protocol's
// completion marker and reports internally consistent usage.
type StreamUsageCase struct {
	client *Client
}

func (c *StreamUsageCase) ID() string                    { return "messages:stream-usage" }
func (c *StreamUsageCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *StreamUsageCase) Name() string                  { return "stream-usage" }
func (c *StreamUsageCase) Desc() string {
	return "POST /v1/messages ends with a completion marker and reports consistent usage"
}

func (c *StreamUsageCase) Run(ctx context.Context, model string) *registry.CompatResult {
	req := &Request{
		Model:     model,
		MaxTokens: 1024,
		Messages:  []Message{{Role: "user", Content: "Reply with exactly the word: pong"}},
	}
	res, err := c.client.Send(ctx, req)
	if err != nil {
		return cases.FailEx(messagesExchanges(res), "request failed: %v", err)
	}
	exs := messagesExchanges(res)
	ex := res.Exchange
	if ex.Terminal == "" {
		return cases.FailEx(exs, "response has no completion marker")
	}
	if len(ex.UsageIssues) > 0 {
		return cases.FailEx(exs, "usage issues: %s", strings.Join(ex.UsageIssues, "; "))
	}
	return cases.PassEx(exs, "completion marker "+ex.Terminal+" observed; usage consistent")
}
