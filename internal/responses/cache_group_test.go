package responses

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/config"
	"llm-api-test/internal/registry"
)

func TestCacheGroupProbe(t *testing.T) {
	var seen *Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeRequest(t, r)
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"CACHE_OK"}`,
			`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2000,"output_tokens":5,"input_tokens_details":{"cached_tokens":1000}}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "warm1", Branch: "warm", Prompt: "hello prompt"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if seen == nil || !seen.Stream || seen.MaxOutputTokens == nil || *seen.MaxOutputTokens != 300 {
		t.Errorf("request = %+v, want streamed max_output_tokens=300", seen)
	}
	if seen.Input != "hello prompt" {
		t.Errorf("input = %v, want hello prompt", seen.Input)
	}
	if res.Content != "CACHE_OK" || res.TTFB <= 0 || res.TTFT <= 0 || res.Total <= 0 {
		t.Errorf("result = %+v, want CACHE_OK with timings", res)
	}
	if res.InputTokens != 2000 || res.Cached != 1000 || !res.HitObserved || !res.InputObserved {
		t.Errorf("usage fields = %+v, want input=2000 cached=1000 observed", res)
	}
}

func TestCacheGroupProbeReasoningEffort(t *testing.T) {
	var seen *Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeRequest(t, r)
		writeSSE(w,
			`{"type":"response.output_text.delta","delta":"CACHE_OK"}`,
			`{"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":2}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()
	cc := Format().CacheGroups(registry.Params{Config: &config.Config{BaseURL: server.URL, APIKey: "k"}, ReasoningEffort: "none"})
	res := cc.RunProbe(context.Background(), "m", registry.CacheProbe{Group: 0, Phase: "warm1", Branch: "warm", Prompt: "p"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if seen.Reasoning == nil || seen.Reasoning.Effort != "none" {
		t.Errorf("reasoning = %+v, want effort none", seen.Reasoning)
	}
}
