package responses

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

func responsesBaseBody(model string) map[string]any {
	return map[string]any{
		"model":             model,
		"input":             "Reply with exactly the word: pong",
		"max_output_tokens": 16,
	}
}

// negativeCases are the error-contract cases appended to the responses format.
func negativeCases(client *Client) []registry.CompatCase {
	base := responsesBaseBody
	return []registry.CompatCase{
		&negativeCase{client: client, id: "responses:auth-invalid", name: "auth-invalid",
			desc: "POST /responses rejects an invalid API key", body: base, auth: registry.AuthInvalid},
		&negativeCase{client: client, id: "responses:auth-missing", name: "auth-missing",
			desc: "POST /responses rejects a request without an API key", body: base, auth: registry.AuthMissing},
		&negativeCase{client: client, id: "responses:missing-model", name: "missing-model",
			desc: "POST /responses rejects a request without model",
			body: func(model string) map[string]any {
				b := base(model)
				delete(b, "model")
				return b
			}},
		&negativeCase{client: client, id: "responses:missing-required", name: "missing-required",
			desc: "POST /responses rejects a request without input",
			body: func(model string) map[string]any {
				b := base(model)
				delete(b, "input")
				return b
			}},
		&negativeCase{client: client, id: "responses:invalid-param", name: "invalid-param",
			desc: "POST /responses rejects a negative output budget",
			body: func(model string) map[string]any {
				b := base(model)
				b["max_output_tokens"] = -1
				return b
			}},
		&negativeCase{client: client, id: "responses:missing-tool-output", name: "missing-tool-output",
			desc: "POST /responses rejects a function_call without a function_call_output",
			body: func(model string) map[string]any {
				b := base(model)
				b["input"] = []any{map[string]any{
					"type":      "function_call",
					"name":      "record",
					"call_id":   "call_missing",
					"arguments": "{}",
				}}
				return b
			}},
		&negativeCase{client: client, id: "responses:orphan-tool-output", name: "orphan-tool-output",
			desc: "POST /responses rejects a function_call_output without a matching function_call",
			body: func(model string) map[string]any {
				b := base(model)
				b["input"] = []any{map[string]any{
					"type":    "function_call_output",
					"call_id": "call_orphan",
					"output":  "synthetic",
				}}
				return b
			}},
	}
}
