package messages

import (
	"context"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheCase runs a simulated agent session against the messages API to
// observe prompt-cache behavior end-to-end. The request mirrors Claude Code's
// cache layout: ephemeral breakpoints on the system block, the last tool
// definition, and the last history message's text content block (design.md
// "cache").
type CacheCase struct {
	client          *Client
	reasoningEffort string
}

func (c *CacheCase) ID() string { return "messages:cache" }
func (c *CacheCase) Desc() string {
	return "POST /v1/messages prompt-cache hit rate over a simulated session"
}

// cachePromptContent wraps a prompt in a text content block carrying an
// ephemeral cache_control breakpoint (the Anthropic wire shape).
func cachePromptContent(text string) []map[string]any {
	return []map[string]any{{
		"type":          "text",
		"text":          text,
		"cache_control": map[string]any{"type": "ephemeral"},
	}}
}

func (c *CacheCase) RunSession(ctx context.Context, model string, turns int, progress func(done int)) []registry.CacheTurn {
	history := make([]Message, 0, 2*turns+1)
	result := make([]registry.CacheTurn, 0, turns)
	for i := 0; i < turns && i < len(cases.CacheQuestions); i++ {
		history = append(history, Message{Role: "user", Content: cachePromptContent(cases.CacheQuestions[i])})

		req := &Request{
			Model:     model,
			MaxTokens: 300,
			System: []SystemBlock{{
				Type:         "text",
				Text:         cases.CacheSystemPrompt,
				CacheControl: &CacheControl{Type: "ephemeral"},
			}},
			Tools:    cacheTools(),
			Messages: history,
		}
		if c.reasoningEffort == "none" {
			req.Thinking = &Thinking{Type: "disabled"}
		}
		start := time.Now()
		res, err := c.client.Send(ctx, req)
		if progress != nil {
			progress(i + 1)
		}
		turn := registry.CacheTurn{Turn: i + 1}
		if err != nil {
			turn.Err = err
			return append(result, turn) // session aborts: history is broken
		}
		turn.Total = time.Since(start)
		if res.Usage != nil {
			// Anthropic reports input_tokens as the uncached remainder; the
			// total prompt is input + cache read + cache creation.
			turn.InputTokens = res.Usage.InputTokens
			turn.Cached = res.Usage.CacheReadInputTokens
			turn.CacheWrite = res.Usage.CacheCreationInputTokens
		}
		usageRaw := res.Exchange.Usage
		if len(usageRaw) == 0 {
			usageRaw = httpx.JSONMember([]byte(res.Raw), "usage")
		}
		turn.InputObserved = httpx.JSONPathPresent(usageRaw, "input_tokens")
		turn.HitObserved = httpx.JSONPathPresent(usageRaw, "cache_read_input_tokens")
		result = append(result, turn)

		// The breakpoint was consumed by this request; replace the newest
		// message with plain content so the next turn positions a single
		// content-block breakpoint on the new message.
		history[len(history)-1].Content = cases.CacheQuestions[i]
		history = append(history, Message{Role: "assistant", Content: res.Content})
	}
	return result
}

// cacheTools wraps the shared tool schemas in the messages wire format. The
// last tool carries the cache breakpoint covering [system + tools].
func cacheTools() []Tool {
	tools := make([]Tool, len(cases.CacheTools))
	for i, tl := range cases.CacheTools {
		tools[i] = Tool{
			Name:        tl.Name,
			Description: tl.Description,
			InputSchema: cases.MustJSON(tl.Schema),
		}
	}
	tools[len(tools)-1].CacheControl = &CacheControl{Type: "ephemeral"}
	return tools
}
