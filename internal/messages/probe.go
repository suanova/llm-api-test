package messages

import (
	"context"
	"encoding/json"
	"fmt"

	"llm-api-test/internal/cases"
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
	return cases.JudgeProbe(c.profile, c.id, res.Exchange)
}

// probeStopItems returns n synthetic stop strings.
func probeStopItems(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("stop_%d", i)
	}
	return out
}

// probeCases are the sampling/parameter probes for the messages format.
func probeCases(client *Client, prof *profile.Profile) []registry.CompatCase {
	base := messagesBaseBody
	with := func(key string, val any) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b[key] = val
			return b
		}
	}
	mk := func(name, desc string, body func(string) map[string]any) registry.CompatCase {
		return &probeCase{client: client, profile: prof, id: "messages:" + name, name: name, desc: desc, body: body}
	}
	return []registry.CompatCase{
		mk("probe-temperature-0", "POST /v1/messages probe temperature=0", with("temperature", 0)),
		mk("probe-temperature-1", "POST /v1/messages probe temperature=1", with("temperature", 1)),
		mk("probe-temperature-below", "POST /v1/messages probe temperature=-0.1", with("temperature", -0.1)),
		mk("probe-temperature-above", "POST /v1/messages probe temperature=1.1", with("temperature", 1.1)),
		mk("probe-top_p-0", "POST /v1/messages probe top_p=0", with("top_p", 0)),
		mk("probe-top_p-1", "POST /v1/messages probe top_p=1", with("top_p", 1)),
		mk("probe-top_p-above", "POST /v1/messages probe top_p=1.1", with("top_p", 1.1)),
		mk("probe-stop-16", "POST /v1/messages probe stop_sequences list of 16", with("stop_sequences", probeStopItems(16))),
		mk("probe-stop-17", "POST /v1/messages probe stop_sequences list of 17", with("stop_sequences", probeStopItems(17))),
		mk("probe-max-tokens-0", "POST /v1/messages probe max_tokens=0", with("max_tokens", 0)),
	}
}
