package chat

import (
	"context"
	"encoding/json"
	"fmt"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

// probeCase sends one parameter-matrix probe. With a profile it is judged
// against the baseline snapshot; without one it is observation-only.
type probeCase struct {
	client  *Client
	profile *profile.Profile
	id      string
	name    string
	desc    string
	body    func(model string) map[string]any
	facts   func(res *Result) map[string]string
}

func (c *probeCase) ID() string                    { return c.id }
func (c *probeCase) Name() string                  { return c.name }
func (c *probeCase) Desc() string                  { return c.desc }
func (c *probeCase) Intent() registry.CompatIntent { return registry.IntentProbe }

func (c *probeCase) Run(ctx context.Context, model string) *registry.CompatResult {
	body, err := json.Marshal(c.body(model))
	if err != nil {
		return cases.Fail("encode request: %v", err)
	}
	res, err := c.client.SendRaw(ctx, body, registry.AuthDefault)
	if res == nil {
		return cases.Fail("request failed: %v", err)
	}
	if c.facts != nil {
		if f := c.facts(res); len(f) > 0 {
			res.Exchange.Facts = f
		}
	}
	return cases.JudgeProbe(c.profile, c.id, res.Exchange)
}

// stopItems returns n synthetic stop strings.
func stopItems(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("stop_%d", i)
	}
	return out
}

// chatLogprobsPresent reports whether the response body carried a non-null
// choices[0].logprobs object.
func chatLogprobsPresent(res *Result) map[string]string {
	present := "false"
	if choicesRaw := httpx.JSONMember([]byte(res.Raw), "choices"); choicesRaw != nil {
		var choices []map[string]json.RawMessage
		if json.Unmarshal(choicesRaw, &choices) == nil && len(choices) > 0 {
			if lp, ok := choices[0]["logprobs"]; ok && len(lp) > 0 && string(lp) != "null" {
				present = "true"
			}
		}
	}
	return map[string]string{"logprobs_present": present}
}

// probeCases are the sampling/parameter probes for the chat format.
func probeCases(client *Client, prof *profile.Profile) []registry.CompatCase {
	base := chatBaseBody
	with := func(key string, val any) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b[key] = val
			return b
		}
	}
	withLogprobs := func(top int) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b["logprobs"] = true
			b["top_logprobs"] = top
			return b
		}
	}
	mk := func(name, desc string, body func(string) map[string]any, facts func(*Result) map[string]string) registry.CompatCase {
		return &probeCase{client: client, profile: prof, id: "chat:" + name, name: name, desc: desc, body: body, facts: facts}
	}
	return []registry.CompatCase{
		mk("probe-temperature-0", "POST /v1/chat/completions probe temperature=0", with("temperature", 0), nil),
		mk("probe-temperature-2", "POST /v1/chat/completions probe temperature=2", with("temperature", 2), nil),
		mk("probe-temperature-below", "POST /v1/chat/completions probe temperature=-0.1", with("temperature", -0.1), nil),
		mk("probe-temperature-above", "POST /v1/chat/completions probe temperature=2.1", with("temperature", 2.1), nil),
		mk("probe-top_p-0", "POST /v1/chat/completions probe top_p=0", with("top_p", 0), nil),
		mk("probe-top_p-1", "POST /v1/chat/completions probe top_p=1", with("top_p", 1), nil),
		mk("probe-top_p-above", "POST /v1/chat/completions probe top_p=1.1", with("top_p", 1.1), nil),
		mk("probe-stop-16", "POST /v1/chat/completions probe stop list of 16", with("stop", stopItems(16)), nil),
		mk("probe-stop-17", "POST /v1/chat/completions probe stop list of 17", with("stop", stopItems(17)), nil),
		mk("probe-logprobs-0", "POST /v1/chat/completions probe logprobs top_logprobs=0", withLogprobs(0), chatLogprobsPresent),
		mk("probe-logprobs-20", "POST /v1/chat/completions probe logprobs top_logprobs=20", withLogprobs(20), chatLogprobsPresent),
		mk("probe-logprobs-21", "POST /v1/chat/completions probe logprobs top_logprobs=21", withLogprobs(21), nil),
		mk("probe-max-tokens-0", "POST /v1/chat/completions probe max_completion_tokens=0", with("max_completion_tokens", 0), nil),
	}
}
