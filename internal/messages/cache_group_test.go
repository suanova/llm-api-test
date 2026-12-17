package messages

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
			`{"type":"message_start","message":{"usage":{"input_tokens":1000,"cache_creation_input_tokens":500,"cache_read_input_tokens":1000}}}`,
			`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"CACHE_OK"}}`,
			`{"type":"content_block_stop"}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()

	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "warm1", Branch: "warm", Prompt: "hello prompt"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if seen == nil || !seen.Stream || seen.MaxTokens != 300 {
		t.Errorf("request = %+v, want streamed max_tokens=300", seen)
	}
	if len(seen.Messages) != 1 || seen.Messages[0].CacheControl == nil || seen.Messages[0].CacheControl.Type != "ephemeral" {
		t.Errorf("messages = %+v, want one message with ephemeral cache_control", seen.Messages)
	}
	if res.Content != "CACHE_OK" || res.TTFB <= 0 || res.TTFT <= 0 || res.Total <= 0 {
		t.Errorf("result = %+v, want CACHE_OK with timings", res)
	}
	if res.InputTokens != 1000 || res.Cached != 1000 || res.CacheWrite != 500 || !res.HitObserved || !res.InputObserved {
		t.Errorf("usage fields = %+v, want input=1000 cached=1000 write=500 observed", res)
	}
}

func TestCacheGroupProbeReasoningEffort(t *testing.T) {
	var seen *Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeRequest(t, r)
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"CACHE_OK"}}`,
			`{"type":"content_block_stop"}`,
			`{"type":"message_delta","usage":{"output_tokens":2}}`,
			`{"type":"message_stop"}`,
		)
	}))
	defer server.Close()
	cc := Format().CacheGroups(registry.Params{Config: &config.Config{BaseURL: server.URL, APIKey: "k"}, ReasoningEffort: "none"})
	res := cc.RunProbe(context.Background(), "m", registry.CacheProbe{Group: 0, Phase: "warm1", Branch: "warm", Prompt: "p"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if seen.Thinking == nil || seen.Thinking.Type != "disabled" {
		t.Errorf("thinking = %+v, want type disabled", seen.Thinking)
	}
}
