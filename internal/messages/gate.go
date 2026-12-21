package messages

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// GateCase is the messages TTFT gate case.
type GateCase struct{ *BenchmarkCase }

func (c *GateCase) ID() string   { return "messages:gate" }
func (c *GateCase) Desc() string { return "POST /v1/messages TTFT gate scenario" }

// RunGate runs one streamed TTFT-gate request: the shared prefix goes in a
// cached system block, the unique suffix in the user message, and the output
// cap uses max_tokens. The caller passes reasoning effort none, which maps to
// thinking disabled.
func (c *BenchmarkCase) RunGate(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
	maxTokens := c.maxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	req := &Request{
		Model:     model,
		MaxTokens: maxTokens,
		System: []SystemBlock{{
			Type:         "text",
			Text:         p.Prefix,
			CacheControl: &CacheControl{Type: "ephemeral"},
		}},
		Messages: []Message{{Role: "user", Content: p.Suffix}},
	}
	if c.reasoningEffort == "none" {
		req.Thinking = &Thinking{Type: "disabled"}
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
	m.Terminal = res.Exchange.Terminal != ""
	if res.Usage != nil {
		m.CachedTokens = res.Usage.CacheReadInputTokens
		m.CacheWriteTokens = res.Usage.CacheCreationInputTokens
	}
	if len(res.Exchange.Usage) > 0 {
		m.InputObserved = httpx.JSONPathPresent(res.Exchange.Usage, "input_tokens")
		m.HitObserved = httpx.JSONPathPresent(res.Exchange.Usage, "cache_read_input_tokens")
	}
	return &m
}
