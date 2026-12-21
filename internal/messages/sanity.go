package messages

import (
	"context"

	"llm-api-test/internal/registry"
)

// SanityCase runs one quality-sanity prompt as a non-streamed messages
// request with thinking disabled and a fixed output cap.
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
		Model:     model,
		MaxTokens: maxTokens,
		Messages:  []Message{{Role: "user", Content: prompt}},
	}
	if c.reasoningEffort == "none" {
		req.Thinking = &Thinking{Type: "disabled"}
	}
	res, err := c.client.Send(ctx, req)
	out := &registry.SanityResult{Err: err}
	if res != nil {
		out.Content = res.Content
		out.Exchange = res.Exchange
	}
	return out
}
