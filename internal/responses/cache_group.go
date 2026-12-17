package responses

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheGroupCase sends streamed responses requests for the groups-design
// cache measurement.
type CacheGroupCase struct {
	client          *Client
	reasoningEffort string
}

func (c *CacheGroupCase) ID() string   { return "responses:cache-groups" }
func (c *CacheGroupCase) Desc() string { return "POST /responses prompt-cache group probes" }

func (c *CacheGroupCase) RunProbe(ctx context.Context, model string, probe registry.CacheProbe) *registry.CacheProbeResult {
	maxTokens := 300
	req := &Request{Model: model, Input: probe.Prompt, MaxOutputTokens: &maxTokens}
	if c.reasoningEffort != "" {
		req.Reasoning = &Reasoning{Effort: c.reasoningEffort}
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
		out.InputObserved = httpx.JSONPathPresent(usageRaw, "input_tokens")
		out.HitObserved = httpx.JSONPathPresent(usageRaw, "input_tokens_details", "cached_tokens")
		if res.Usage != nil {
			out.InputTokens = res.Usage.InputTokens
			if res.Usage.InputTokensDetails != nil {
				out.Cached = res.Usage.InputTokensDetails.CachedTokens
			}
		}
	}
	out.Err = err
	return out
}
