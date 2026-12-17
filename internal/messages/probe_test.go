package messages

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

func newMessagesProbeServer(t *testing.T) *httptest.Server {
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
		if v, ok := body["temperature"].(float64); ok && (v < 0 || v > 1) {
			reject("temperature")
			return
		}
		if v, ok := body["top_p"].(float64); ok && (v < 0 || v > 1) {
			reject("top_p")
			return
		}
		if s, ok := body["stop_sequences"].([]any); ok && len(s) > 16 {
			reject("stop_sequences")
			return
		}
		if v, ok := body["max_tokens"].(float64); ok && v == 0 {
			reject("max_tokens")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
}

func messagesProbeProfile() *profile.Profile {
	rejected := map[string]bool{
		"messages:probe-temperature-below": true,
		"messages:probe-temperature-above": true,
		"messages:probe-top_p-above":       true,
		"messages:probe-stop-17":           true,
		"messages:probe-max-tokens-0":      true,
	}
	probes := map[string]profile.ProbeObservation{}
	for _, c := range probeCases(New("http://unused", "k", nil, false), nil) {
		obs := profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}
		if rejected[c.ID()] {
			obs.Outcome = profile.OutcomeRejected
			obs.HTTPStatus = 400
		}
		probes[c.ID()] = obs
	}
	return &profile.Profile{Version: profile.Version, Probes: probes}
}

func TestMessagesProbesMatchProfile(t *testing.T) {
	server := newMessagesProbeServer(t)
	defer server.Close()
	serverClient := New(server.URL, "test-key", nil, false)
	probes := probeCases(serverClient, messagesProbeProfile())
	if len(probes) != 10 {
		t.Fatalf("probes = %d, want 10", len(probes))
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

func TestMessagesProbeRequestShapes(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	checks := map[string]func(t *testing.T, b map[string]any){
		"messages:probe-temperature-0":     func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 0) },
		"messages:probe-temperature-1":     func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 1) },
		"messages:probe-temperature-below": func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", -0.1) },
		"messages:probe-temperature-above": func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "temperature", 1.1) },
		"messages:probe-top_p-0":           func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "top_p", 0) },
		"messages:probe-top_p-1":           func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "top_p", 1) },
		"messages:probe-top_p-above":       func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "top_p", 1.1) },
		"messages:probe-stop-16": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop_sequences"].([]any); !ok || len(s) != 16 {
				t.Errorf("stop_sequences = %#v, want 16 items", b["stop_sequences"])
			}
		},
		"messages:probe-stop-17": func(t *testing.T, b map[string]any) {
			if s, ok := b["stop_sequences"].([]any); !ok || len(s) != 17 {
				t.Errorf("stop_sequences = %#v, want 17 items", b["stop_sequences"])
			}
		},
		"messages:probe-max-tokens-0": func(t *testing.T, b map[string]any) { assertMessagesProbeFloat(t, b, "max_tokens", 0) },
	}
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		byID[c.ID()] = c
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

func assertMessagesProbeFloat(t *testing.T, body map[string]any, key string, want float64) {
	t.Helper()
	got, ok := body[key].(float64)
	if !ok || got != want {
		t.Errorf("%s = %v, want %v", key, body[key], want)
	}
}

func TestMessagesProbeObservationOnly(t *testing.T) {
	server := newMessagesProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		byID[c.ID()] = c
	}
	accepted := byID["messages:probe-temperature-1"].Run(context.Background(), "m")
	if accepted.Verdict != registry.VerdictInconclusive || !strings.Contains(accepted.Detail, "observed accepted") {
		t.Errorf("accepted observation = %+v, want INCONCLUSIVE observed accepted", accepted)
	}
	rejected := byID["messages:probe-temperature-above"].Run(context.Background(), "m")
	if rejected.Verdict != registry.VerdictInconclusive || !strings.Contains(rejected.Detail, "observed rejected") {
		t.Errorf("rejected observation = %+v, want INCONCLUSIVE observed rejected", rejected)
	}
}
