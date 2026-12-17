package chat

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
			`{"choices":[{"delta":{"content":"CACHE_OK"}}]}`,
			`{"usage":{"prompt_tokens":2000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":1000}}}`,
			"[DONE]",
		)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true) // streamed
	res := (&CacheGroupCase{client: client}).RunProbe(context.Background(), "m", registry.CacheProbe{
		Group: 0, Phase: "warm1", Branch: "warm", Prompt: "hello prompt",
	})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if !seen.Stream || seen.StreamOptions == nil || !seen.StreamOptions.IncludeUsage {
		t.Errorf("request stream/usage options = %v/%+v, want streamed with include_usage", seen.Stream, seen.StreamOptions)
	}
	if seen.MaxCompletionTokens == nil || *seen.MaxCompletionTokens != 300 {
		t.Errorf("max_completion_tokens = %v, want 300", seen.MaxCompletionTokens)
	}
	if len(seen.Messages) != 1 || seen.Messages[0].Content != "hello prompt" {
		t.Errorf("messages = %+v, want one user prompt", seen.Messages)
	}
	if res.Content != "CACHE_OK" || res.TTFB <= 0 || res.TTFT <= 0 || res.Total <= 0 {
		t.Errorf("result = %+v, want CACHE_OK with timings", res)
	}
	if res.InputTokens != 2000 || res.Cached != 1000 || !res.HitObserved || !res.InputObserved {
		t.Errorf("usage fields = %+v, want input=2000 cached=1000 observed", res)
	}
}

func TestCacheGroupProbeMissingHitField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`{"choices":[{"delta":{"content":"CACHE_OK"}}]}`,
			`{"usage":{"prompt_tokens":2000,"completion_tokens":5}}`,
			"[DONE]",
		)
	}))
	defer server.Close()
	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "cold", Branch: "cold", Prompt: "p"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if res.HitObserved || res.Cached != 0 {
		t.Errorf("result = %+v, want HitObserved=false cached=0", res)
	}
	if !res.InputObserved || res.InputTokens != 2000 {
		t.Errorf("result = %+v, want InputObserved=true input=2000", res)
	}
}

func TestCacheGroupProbeHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		writeSSE(w, `{"error":"boom"}`)
	}))
	defer server.Close()
	res := (&CacheGroupCase{client: New(server.URL, "test-key", nil, true)}).RunProbe(context.Background(), "m",
		registry.CacheProbe{Group: 0, Phase: "prewarm", Branch: "warm", Prompt: "p"})
	if res.Err == nil {
		t.Fatal("expected error for HTTP 500")
	}
	if res.HitObserved {
		t.Errorf("failed probe HitObserved = true, want false")
	}
}

func TestCacheGroupProbeReasoningEffort(t *testing.T) {
	var seen *Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeRequest(t, r)
		writeSSE(w, `{"choices":[{"delta":{"content":"CACHE_OK"}}]}`, `{"usage":{"prompt_tokens":10,"completion_tokens":2}}`, "[DONE]")
	}))
	defer server.Close()
	cc := Format().CacheGroups(registry.Params{Config: &config.Config{BaseURL: server.URL, APIKey: "k"}, ReasoningEffort: "none"})
	res := cc.RunProbe(context.Background(), "m", registry.CacheProbe{Group: 0, Phase: "warm1", Branch: "warm", Prompt: "p"})
	if res.Err != nil {
		t.Fatalf("unexpected error: %v", res.Err)
	}
	if seen.ReasoningEffort != "none" {
		t.Errorf("reasoning_effort = %q, want none", seen.ReasoningEffort)
	}
}
