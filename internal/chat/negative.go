package chat

import (
	"context"
	"encoding/json"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
)

// negativeCase sends a malformed or unauthorised raw request and expects the
// endpoint to reject it with a 4xx and an error object.
type negativeCase struct {
	client *Client
	id     string
	name   string
	desc   string
	body   func(model string) map[string]any
	auth   registry.AuthMode
}

func (c *negativeCase) ID() string                    { return c.id }
func (c *negativeCase) Name() string                  { return c.name }
func (c *negativeCase) Desc() string                  { return c.desc }
func (c *negativeCase) Intent() registry.CompatIntent { return registry.IntentNegative }

func (c *negativeCase) Run(ctx context.Context, model string) *registry.CompatResult {
	body, err := json.Marshal(c.body(model))
	if err != nil {
		return cases.Fail("encode request: %v", err)
	}
	res, err := c.client.SendRaw(ctx, body, c.auth)
	if res == nil {
		return cases.Fail("request failed: %v", err)
	}
	return cases.JudgeRejection(res.Exchange)
}

func chatBaseBody(model string) map[string]any {
	return map[string]any{
		"model": model,
		"messages": []any{
			map[string]any{"role": "user", "content": "Reply with exactly the word: pong"},
		},
		"max_completion_tokens": 16,
	}
}

// negativeCases are the error-contract cases appended to the chat format.
func negativeCases(client *Client) []registry.CompatCase {
	base := chatBaseBody
	return []registry.CompatCase{
		&negativeCase{client: client, id: "chat:auth-invalid", name: "auth-invalid",
			desc: "POST /v1/chat/completions rejects an invalid API key", body: base, auth: registry.AuthInvalid},
		&negativeCase{client: client, id: "chat:auth-missing", name: "auth-missing",
			desc: "POST /v1/chat/completions rejects a request without an API key", body: base, auth: registry.AuthMissing},
		&negativeCase{client: client, id: "chat:missing-model", name: "missing-model",
			desc: "POST /v1/chat/completions rejects a request without model",
			body: func(model string) map[string]any {
				b := base(model)
				delete(b, "model")
				return b
			}},
		&negativeCase{client: client, id: "chat:missing-required", name: "missing-required",
			desc: "POST /v1/chat/completions rejects a request without messages",
			body: func(model string) map[string]any {
				b := base(model)
				delete(b, "messages")
				return b
			}},
		&negativeCase{client: client, id: "chat:invalid-param", name: "invalid-param",
			desc: "POST /v1/chat/completions rejects a negative output budget",
			body: func(model string) map[string]any {
				b := base(model)
				b["max_completion_tokens"] = -1
				return b
			}},
	}
}
