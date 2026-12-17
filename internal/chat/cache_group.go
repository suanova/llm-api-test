package chat

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheGroupCase sends streamed chat requests for the groups-design cache
// measurement.
type CacheGroupCase struct {
	client          *Client
	reasoningEffort string
}

func (c *CacheGroupCase) ID() string   { return "chat:cache-groups" }
func (c *CacheGroupCase) Desc() string { return "POST /v1/chat/completions prompt-cache group probes" }

func (c *CacheGroupCase) RunProbe(ctx context.Context, model string, probe registry.CacheProbe) *registry.CacheProbeResult {
	maxTokens := 300
	req := &Request{
		Model:               model,
		Messages:            []Message{{Role: "user", Content: probe.Prompt}},
		StreamOptions:       &StreamOptions{IncludeUsage: true},
		MaxCompletionTokens: &maxTokens,
		ReasoningEffort:     c.reasoningEffort,
	}
	res, err := c.client.Send(ctx, req)
	out := &registry.CacheProbeResult{}
	if res != nil {
		out.TTFB, out.TTFT, out.Total = res.Metrics.TTFB, res.Metrics.TTFT, res.Metrics.Total
		out.Content = res.Content
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		out.InputObserved = httpx.JSONPathPresent(usageRaw, "prompt_tokens")
		out.HitObserved = httpx.JSONPathPresent(usageRaw, "prompt_tokens_details", "cached_tokens") ||
			httpx.JSONPathPresent(usageRaw, "prompt_cache_hit_tokens")
		if res.Usage != nil {
			out.InputTokens = res.Usage.PromptTokens
			out.Cached = res.Usage.cachedTokens()
		}
	}
	out.Err = err
	return out
}
