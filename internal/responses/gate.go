package responses

import (
	"context"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// GateCase is the responses TTFT gate case.
type GateCase struct{ *BenchmarkCase }

func (c *GateCase) ID() string   { return "responses:gate" }
func (c *GateCase) Desc() string { return "POST /responses TTFT gate scenario" }

// RunGate runs one streamed TTFT-gate request: the shared prefix and unique
// suffix go in the input string, the output cap uses max_output_tokens, and
// the caller passes reasoning effort none so thinking stays off.
func (c *BenchmarkCase) RunGate(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
	maxTokens := c.maxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	req := &Request{
		Model:           model,
		Input:           cases.GatePromptText(p.Prefix, p.Suffix),
		MaxOutputTokens: &maxTokens,
	}
	if c.reasoningEffort != "" {
		req.Reasoning = &Reasoning{Effort: c.reasoningEffort}
	}
	res, err := c.client.Send(ctx, req)
	if err != nil {
		if res == nil {
			return &registry.Metrics{Err: err}
		}
		m := res.Metrics
		m.Err = err
		return &m
	}
	m := res.Metrics
	m.Content = res.Content
	m.Terminal = res.Exchange.Terminal != "" || res.Finish == "incomplete"
	if res.Usage != nil && res.Usage.InputTokensDetails != nil {
		m.CachedTokens = res.Usage.InputTokensDetails.CachedTokens
	}
	if len(res.Exchange.Usage) > 0 {
		m.InputObserved = httpx.JSONPathPresent(res.Exchange.Usage, "input_tokens")
		m.HitObserved = httpx.JSONPathPresent(res.Exchange.Usage, "input_tokens_details", "cached_tokens")
	}
	return &m
}
