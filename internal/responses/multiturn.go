package responses

import (
	"context"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// MultiturnCase verifies that the endpoint accepts assistant history and uses
// it to answer a follow-up turn.
type MultiturnCase struct {
	client *Client
}

func (c *MultiturnCase) ID() string                    { return "responses:multiturn" }
func (c *MultiturnCase) Name() string                  { return "multiturn" }
func (c *MultiturnCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *MultiturnCase) Desc() string {
	return "POST /responses continues a multi-turn conversation using assistant history"
}

func (c *MultiturnCase) Run(ctx context.Context, model string) *registry.CompatResult {
	first := &Request{Model: model, Input: cases.MultiturnRememberPrompt}
	res1, err := c.client.Send(ctx, first)
	exs := responsesExchanges(res1)
	if err != nil {
		return cases.FailEx(exs, "turn 1: request failed: %v", err)
	}
	if strings.TrimSpace(res1.Content) == "" {
		return cases.FailEx(exs, "turn 1: no assistant output")
	}
	zero := 0.0
	req := &Request{
		Model: model,
		Input: []any{
			map[string]any{"role": "user", "content": cases.MultiturnRememberPrompt},
			map[string]any{"role": "assistant", "content": res1.Content},
			map[string]any{"role": "user", "content": cases.MultiturnRecallPrompt},
		},
		// The assertion below is an exact match on model output, so the
		// request must be deterministic: providers default to temperature 1.0,
		// and reasoning models can reinterpret open-ended questions, both of
		// which make the test flaky.
		Temperature: &zero,
	}
	res, err := c.client.Send(ctx, req)
	exs = append(exs, responsesExchanges(res)...)
	if cases.TemperatureRejected(err) {
		req.Temperature = nil
		res, err = c.client.Send(ctx, req)
		exs = append(exs, responsesExchanges(res)...)
	}
	if err != nil {
		return cases.FailEx(exs, "turn 2: request failed: %v", err)
	}
	if strings.TrimSpace(res.Content) != cases.MultiturnAnswer {
		return cases.FailEx(exs, "follow-up answer = %q, want %q", res.Content, cases.MultiturnAnswer)
	}
	return cases.PassEx(exs, "assistant history recalled in follow-up turn")
}
