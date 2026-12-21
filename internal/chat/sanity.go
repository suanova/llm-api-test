package chat

import (
	"context"

	"llm-api-test/internal/registry"
)

// SanityCase runs one quality-sanity prompt as a non-streamed chat request
// with thinking disabled and a fixed output cap.
type SanityCase struct {
	client          *Client
	maxTokens       int
	reasoningEffort string
}

func (c *SanityCase) RunSanity(ctx context.Context, model, prompt string) *registry.SanityResult {
	maxTokens := c.maxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	req := &Request{
		Model:           model,
		Messages:        []Message{{Role: "user", Content: prompt}},
		MaxTokens:       &maxTokens,
		ReasoningEffort: c.reasoningEffort,
	}
	res, err := c.client.Send(ctx, req)
	out := &registry.SanityResult{Err: err}
	if res != nil {
		out.Content = res.Content
		out.Exchange = res.Exchange
	}
	return out
}
