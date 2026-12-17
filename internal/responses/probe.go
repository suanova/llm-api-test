package responses

import (
	"context"
	"encoding/json"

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

// probeCases are the sampling/parameter probes for the responses format.
func probeCases(client *Client, prof *profile.Profile) []registry.CompatCase {
	base := responsesBaseBody
	with := func(key string, val any) func(string) map[string]any {
		return func(model string) map[string]any {
			b := base(model)
			b[key] = val
			return b
		}
	}
	mk := func(name, desc string, body func(string) map[string]any) registry.CompatCase {
		return &probeCase{client: client, profile: prof, id: "responses:" + name, name: name, desc: desc, body: body}
	}
	return []registry.CompatCase{
		mk("probe-temperature-0", "POST /responses probe temperature=0", with("temperature", 0)),
		mk("probe-temperature-2", "POST /responses probe temperature=2", with("temperature", 2)),
		mk("probe-temperature-below", "POST /responses probe temperature=-0.1", with("temperature", -0.1)),
		mk("probe-temperature-above", "POST /responses probe temperature=2.1", with("temperature", 2.1)),
		mk("probe-top_p-0", "POST /responses probe top_p=0", with("top_p", 0)),
		mk("probe-top_p-1", "POST /responses probe top_p=1", with("top_p", 1)),
		mk("probe-top_p-above", "POST /responses probe top_p=1.1", with("top_p", 1.1)),
		mk("probe-max-tokens-0", "POST /responses probe max_output_tokens=0", with("max_output_tokens", 0)),
	}
}
