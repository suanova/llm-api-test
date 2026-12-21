package chat

import (
	"context"
	"encoding/json"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// SemanticCase runs the opt-in parameter-semantics observation requests for
// the chat format.
type SemanticCase struct {
	client *Client
}

func (c *SemanticCase) ID() string { return "chat:semantics" }
func (c *SemanticCase) Desc() string {
	return "POST /v1/chat/completions parameter semantics observations"
}

func (c *SemanticCase) RunSemantic(ctx context.Context, model string, req registry.SemanticRequest) *registry.SemanticResult {
	body := map[string]any{
		"model":    model,
		"messages": []any{map[string]any{"role": "user", "content": req.Prompt}},
	}
	switch req.Kind {
	case registry.SemanticReasoningLow, registry.SemanticReasoningHigh:
		body["max_tokens"] = 4096
		if req.Kind == registry.SemanticReasoningLow {
			body["reasoning_effort"] = "low"
		} else {
			body["reasoning_effort"] = "high"
		}
	case registry.SemanticTemperatureZero:
		body["max_tokens"] = 32
		body["reasoning_effort"] = "none"
		body["temperature"] = 0.0
	case registry.SemanticTemperatureHigh:
		body["max_tokens"] = 32
		body["reasoning_effort"] = "none"
		body["temperature"] = cases.SemanticTemperatureHigh
	case registry.SemanticTopPLow:
		body["max_tokens"] = 32
		body["reasoning_effort"] = "none"
		body["temperature"] = cases.SemanticTemperatureHigh
		body["top_p"] = cases.SemanticTopPLow
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return &registry.SemanticResult{Err: err}
	}
	res, err := c.client.SendRaw(ctx, raw, registry.AuthDefault)
	out := &registry.SemanticResult{Err: err}
	if res != nil {
		out.Content = res.Content
		out.Exchange = res.Exchange
	}
	return out
}
