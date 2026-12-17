package messages

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheGroupCase sends streamed messages requests for the groups-design cache
// measurement. The user message carries an ephemeral cache_control breakpoint
// so Anthropic-style endpoints cache the prompt.
type CacheGroupCase struct {
	client          *Client
	reasoningEffort string
}

func (c *CacheGroupCase) ID() string   { return "messages:cache-groups" }
func (c *CacheGroupCase) Desc() string { return "POST /v1/messages prompt-cache group probes" }

func (c *CacheGroupCase) RunProbe(ctx context.Context, model string, probe registry.CacheProbe) *registry.CacheProbeResult {
	req := &Request{
		Model:     model,
		MaxTokens: 300,
		Messages: []Message{{
			Role:         "user",
			Content:      probe.Prompt,
			CacheControl: &CacheControl{Type: "ephemeral"},
		}},
	}
	if c.reasoningEffort == "none" {
		req.Thinking = &Thinking{Type: "disabled"}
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
		out.HitObserved = httpx.JSONPathPresent(usageRaw, "cache_read_input_tokens")
		if res.Usage != nil {
			out.InputTokens = res.Usage.InputTokens
			out.Cached = res.Usage.CacheReadInputTokens
			out.CacheWrite = res.Usage.CacheCreationInputTokens
		}
	}
	out.Err = err
	return out
}
