package responses

import (
	"context"
	"strings"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// InstructionsCase verifies that the endpoint accepts instructions and
// follows them.
type InstructionsCase struct {
	client *Client
}

func (c *InstructionsCase) ID() string                    { return "responses:instructions" }
func (c *InstructionsCase) Intent() registry.CompatIntent { return registry.IntentPositive }
func (c *InstructionsCase) Name() string                  { return "instructions" }
func (c *InstructionsCase) Desc() string {
	return "POST /responses accepts `instructions` and follows them"
}

func (c *InstructionsCase) Run(ctx context.Context, model string) *registry.CompatResult {
	instructions := "Reply with exactly: hello"
	zero := 0.0
	req := &Request{
		Model:        model,
		Input:        "Say: hello",
		Instructions: &instructions,
		// The assertion below is an exact match on model output, so the
		// request must be deterministic: providers default to temperature 1.0,
		// and reasoning models can reinterpret open-ended questions, both of
		// which make the test flaky.
		Temperature: &zero,
	}
	res, err := c.client.Send(ctx, req)
	exs := responsesExchanges(res)
	if cases.TemperatureRejected(err) {
		req.Temperature = nil
		res, err = c.client.Send(ctx, req)
		exs = append(exs, responsesExchanges(res)...)
	}
	if err != nil {
		return cases.FailEx(exs, "request failed: %v", err)
	}
	if strings.TrimSpace(res.Content) != "hello" {
		return cases.FailEx(exs, "instructions not followed (got %q)", res.Content)
	}
	return cases.PassEx(exs, "instructions followed")
}
