package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

// newChatProbeServer applies chat probe acceptance rules: temperature in
// [0,2], top_p in [0,1], stop up to 16 items, top_logprobs in [0,20], and
// non-zero output budgets.
func newChatProbeServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		reject := func(param string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"type":"invalid_request_error","param":"`+param+`"}}`)
		}
		if v, ok := body["temperature"].(float64); ok && (v < 0 || v > 2) {
			reject("temperature")
			return
		}
		if v, ok := body["top_p"].(float64); ok && (v < 0 || v > 1) {
			reject("top_p")
			return
		}
		if s, ok := body["stop"].([]any); ok && len(s) > 16 {
			reject("stop")
			return
		}
		if v, ok := body["top_logprobs"].(float64); ok && (v < 0 || v > 20) {
			reject("top_logprobs")
			return
		}
		if v, ok := body["max_completion_tokens"].(float64); ok && v == 0 {
			reject("max_completion_tokens")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if lp, ok := body["logprobs"].(bool); ok && lp {
			io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"logprobs":{"content":[{"token":"pong"}]},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
}

func chatProbeProfile() *profile.Profile {
	rejected := map[string]bool{
		"chat:probe-temperature-below": true,
		"chat:probe-temperature-above": true,
		"chat:probe-top_p-above":       true,
		"chat:probe-stop-17":           true,
		"chat:probe-logprobs-21":       true,
		"chat:probe-max-tokens-0":      true,
	}
	probes := map[string]profile.ProbeObservation{}
	for _, c := range probeCases(New("http://unused", "k", nil, false), nil) {
		obs := profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}
		if rejected[c.ID()] {
			obs.Outcome = profile.OutcomeRejected
			obs.HTTPStatus = 400
		}
		if c.ID() == "chat:probe-logprobs-0" || c.ID() == "chat:probe-logprobs-20" {
			obs.Facts = map[string]string{"logprobs_present": "true"}
		}
		probes[c.ID()] = obs
	}
	return &profile.Profile{Version: profile.Version, Probes: probes}
}

func TestChatProbesMatchProfile(t *testing.T) {
	server := newChatProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	probes := probeCases(client, chatProbeProfile())
	if len(probes) != 13 {
		t.Fatalf("probes = %d, want 13", len(probes))
	}
	for _, c := range probes {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictPass {
			t.Errorf("%s verdict = %q, want PASS (detail %s)", c.ID(), res.Verdict, res.Detail)
		}
	}
}

func TestChatProbeRequestShapes(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		byID[c.ID()] = c
	}
	checks := map[string]func(t *testing.T, body map[string]any){
		"chat:probe-temperature-0":     func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", 0) },
		"chat:probe-temperature-2":     func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", 2) },
		"chat:probe-temperature-below": func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", -0.1) },
		"chat:probe-temperature-above": func(t *testing.T, b map[string]any) { assertFloat(t, b, "temperature", 2.1) },
		"chat:probe-top_p-0":           func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_p", 0) },
		"chat:probe-top_p-1":           func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_p", 1) },
		"chat:probe-top_p-above":       func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_p", 1.1) },
		"chat:probe-stop-16": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop"].([]any); !ok || len(s) != 16 {
				t.Errorf("stop = %#v, want 16 items", b["stop"])
			}
		},
		"chat:probe-stop-17": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop"].([]any); !ok || len(s) != 17 {
				t.Errorf("stop = %#v, want 17 items", b["stop"])
			}
		},
		"chat:probe-logprobs-0": func(t *testing.T, b map[string]any) {
			if b["logprobs"] != true {
				t.Errorf("logprobs = %v, want true", b["logprobs"])
			}
			assertFloat(t, b, "top_logprobs", 0)
		},
		"chat:probe-logprobs-20":  func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_logprobs", 20) },
		"chat:probe-logprobs-21":  func(t *testing.T, b map[string]any) { assertFloat(t, b, "top_logprobs", 21) },
		"chat:probe-max-tokens-0": func(t *testing.T, b map[string]any) { assertFloat(t, b, "max_completion_tokens", 0) },
	}
	for id, check := range checks {
		c, ok := byID[id]
		if !ok {
			t.Fatalf("probe %s missing", id)
		}
		got = nil
		c.Run(context.Background(), "m")
		if got == nil {
			t.Fatalf("%s: no request captured", id)
		}
		check(t, got)
	}
}

func assertFloat(t *testing.T, body map[string]any, key string, want float64) {
	t.Helper()
	got, ok := body[key].(float64)
	if !ok || got != want {
		t.Errorf("%s = %v, want %v", key, body[key], want)
	}
}

func TestChatProbeObservationOnly(t *testing.T) {
	server := newChatProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		byID[c.ID()] = c
	}
	accepted := byID["chat:probe-temperature-2"].Run(context.Background(), "m")
	if accepted.Verdict != registry.VerdictInconclusive || !strings.Contains(accepted.Detail, "observed accepted") {
		t.Errorf("accepted observation = %+v, want INCONCLUSIVE observed accepted", accepted)
	}
	rejected := byID["chat:probe-temperature-above"].Run(context.Background(), "m")
	if rejected.Verdict != registry.VerdictInconclusive || !strings.Contains(rejected.Detail, "observed rejected") {
		t.Errorf("rejected observation = %+v, want INCONCLUSIVE observed rejected", rejected)
	}
}

func TestChatProbeFactMismatch(t *testing.T) {
	// Server accepts the request but never returns logprobs.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, chatProbeProfile()) {
		if c.ID() != "chat:probe-logprobs-20" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact logprobs_present") {
			t.Errorf("res = %+v, want FAIL fact logprobs_present", res)
		}
		return
	}
	t.Fatal("chat:probe-logprobs-20 not found")
}
