package messages

import (
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// Format returns the messages format descriptor.
func Format() registry.Format {
	return registry.Format{
		Name: "messages",
		Desc: "Anthropic Messages (POST /v1/messages)",
		Cases: func(p registry.Params) []registry.CompatCase {
			client := New(p.Config.BaseURL, p.Config.APIKey, p.Debug, p.Stream)
			cases := []registry.CompatCase{
				&BasicCase{client: client},
				&SystemCase{client: client},
				&MultiturnCase{client: client},
				&ThinkingCase{client: client},
				&CacheControlCase{client: client},
				&ToolUseCase{client: client},
				&MultiToolCase{client: client},
				&ThinkingToolUseCase{client: client},
				&StreamUsageCase{client: client},
				&TruncationCase{client: client},
			}
			cases = append(cases, probeCases(client, p.Profile)...)
			return append(cases, negativeCases(client)...)
		},
		Benchmark: func(p registry.Params) registry.BenchmarkCase {
			client := New(p.Config.BaseURL, p.Config.APIKey, p.Debug, p.Stream)
			if p.FreshConnection {
				client.http = httpx.FreshClient()
			}
			return &BenchmarkCase{
				client:          client,
				maxTokens:       p.MaxOutputTokens,
				reasoningEffort: p.ReasoningEffort,
			}
		},
		Gate: func(p registry.Params) registry.GateCase {
			client := New(p.Config.BaseURL, p.Config.APIKey, p.Debug, true) // always streamed
			return &GateCase{BenchmarkCase: &BenchmarkCase{client: client, maxTokens: p.MaxOutputTokens, reasoningEffort: p.ReasoningEffort}}
		},
		Sanity: func(p registry.Params) registry.SanityCase {
			return &SanityCase{client: New(p.Config.BaseURL, p.Config.APIKey, p.Debug, false), maxTokens: p.MaxOutputTokens, reasoningEffort: p.ReasoningEffort} // always non-streamed
		},
		Semantics: func(p registry.Params) registry.SemanticCase {
			return &SemanticCase{client: New(p.Config.BaseURL, p.Config.APIKey, p.Debug, false)} // always non-streamed
		},
		Cache: func(p registry.Params) registry.CacheCase {
			return &CacheCase{client: New(p.Config.BaseURL, p.Config.APIKey, p.Debug, false), reasoningEffort: p.ReasoningEffort} // always non-streamed
		},
		CacheGroups: func(p registry.Params) registry.CacheGroupCase {
			return &CacheGroupCase{client: New(p.Config.BaseURL, p.Config.APIKey, p.Debug, true), reasoningEffort: p.ReasoningEffort} // always streamed
		},
		Soak: func(p registry.Params) registry.SoakCase {
			client := New(p.Config.BaseURL, p.Config.APIKey, p.Debug, true) // always streamed
			client.http = soakHTTPClient()                                  // keep idle conns for the probe gaps
			return &SoakCase{client: client}
		},
	}
}
