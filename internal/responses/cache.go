package responses

import (
	"context"
	"encoding/json"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheCase runs a simulated agent session against the responses API to
// observe prompt-cache behavior end-to-end. The prefix is the stable
// instructions, the tool definitions, and the growing input history.
type CacheCase struct {
	client          *Client
	reasoningEffort string
}

func (c *CacheCase) ID() string { return "responses:cache" }
func (c *CacheCase) Desc() string {
	return "POST /responses prompt-cache hit rate over a simulated session"
}

func (c *CacheCase) RunSession(ctx context.Context, model string, turns int, progress func(done int)) []registry.CacheTurn {
	instructions := cases.CacheSystemPrompt
	history := make([]json.RawMessage, 0, 2*turns+1)
	result := make([]registry.CacheTurn, 0, turns)
	for i := 0; i < turns && i < len(cases.CacheQuestions); i++ {
		history = append(history, cases.MustJSON(map[string]any{"role": "user", "content": cases.CacheQuestions[i]}))
		maxTokens := 300
		req := &Request{
			Model:           model,
			Instructions:    &instructions,
			Input:           history,
			Tools:           cacheTools(),
			MaxOutputTokens: &maxTokens,
		}
		if c.reasoningEffort != "" {
			req.Reasoning = &Reasoning{Effort: c.reasoningEffort}
		}
		start := time.Now()
		res, err := c.client.Send(ctx, req)
		if progress != nil {
			progress(i + 1)
		}
		turn := registry.CacheTurn{Turn: i + 1}
		if err != nil {
			turn.Err = err
			return append(result, turn)
		}
		turn.Total = time.Since(start)
		if res.Usage != nil {
			turn.InputTokens = res.Usage.InputTokens
			if res.Usage.InputTokensDetails != nil {
				turn.Cached = res.Usage.InputTokensDetails.CachedTokens
			}
		}
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		turn.InputObserved = httpx.JSONPathPresent(usageRaw, "input_tokens")
		turn.HitObserved = httpx.JSONPathPresent(usageRaw, "input_tokens_details", "cached_tokens")
		result = append(result, turn)
		history = append(history, cases.MustJSON(map[string]any{"role": "assistant", "content": res.Content}))
	}
	return result
}

// cacheTools wraps the shared tool schemas in the responses wire format.
func cacheTools() []Tool {
	tools := make([]Tool, len(cases.CacheTools))
	for i, tl := range cases.CacheTools {
		tools[i] = Tool{
			Type:        "function",
			Name:        tl.Name,
			Description: tl.Description,
			Parameters:  cases.MustJSON(tl.Schema),
		}
	}
	return tools
}
