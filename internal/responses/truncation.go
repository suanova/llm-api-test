package responses

import (
	"context"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// TruncationCase verifies that an output budget shorter than the requested
// answer ends with status "incomplete" (streamed as response.incomplete).
type TruncationCase struct {
	client *Client
}

func (c *TruncationCase) ID() string                    { return "responses:truncation" }
func (c *TruncationCase) Name() string                  { return "truncation" }
func (c *TruncationCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *TruncationCase) Desc() string {
	return "POST /responses reports incomplete when output is truncated"
}

func (c *TruncationCase) Run(ctx context.Context, model string) *registry.CompatResult {
	maxTokens := cases.TruncationMaxTokens
	req := &Request{
		Model:           model,
		Input:           cases.TruncationPrompt,
		MaxOutputTokens: &maxTokens,
	}
	res, err := c.client.Send(ctx, req)
	exs := responsesExchanges(res)
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if res.Finish != "incomplete" {
		return cases.FailEx(exs, "finish = %q, want incomplete", res.Finish)
	}
	if c.client.Stream && !strings.Contains(res.Exchange.Terminal, "response.incomplete") {
		return cases.FailEx(exs, "terminal = %q, want response.incomplete", res.Exchange.Terminal)
	}
	return cases.PassEx(exs, "truncated output ends with response.incomplete")
}
