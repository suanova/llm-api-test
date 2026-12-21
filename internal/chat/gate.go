package chat

import (
	"context"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// GateCase is the chat TTFT gate case.
type GateCase struct{ *BenchmarkCase }

func (c *GateCase) ID() string   { return "chat:gate" }
func (c *GateCase) Desc() string { return "POST /v1/chat/completions TTFT gate scenario" }

// RunGate runs one streamed TTFT-gate request: the shared prefix and unique
// suffix go in one user message, and the output cap uses max_tokens (some
// providers, e.g. DeepSeek, ignore max_completion_tokens). The caller passes
// reasoning_effort none so thinking stays off.
func (c *BenchmarkCase) RunGate(ctx context.Context, model string, p registry.GatePrompt) *registry.Metrics {
	maxTokens := c.maxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	req := &Request{
		Model:           model,
		Messages:        []Message{{Role: "user", Content: cases.GatePromptText(p.Prefix, p.Suffix)}},
		MaxTokens:       &maxTokens,
		ReasoningEffort: c.reasoningEffort,
	}
	if c.client.Stream {
		req.StreamOptions = &StreamOptions{IncludeUsage: true}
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
	if len(res.Exchange.Usage) > 0 {
		m.InputObserved = httpx.JSONPathPresent(res.Exchange.Usage, "prompt_tokens")
		m.HitObserved = httpx.JSONPathPresent(res.Exchange.Usage, "prompt_tokens_details", "cached_tokens") ||
			httpx.JSONPathPresent(res.Exchange.Usage, "prompt_cache_hit_tokens")
	}
	return &m
}
