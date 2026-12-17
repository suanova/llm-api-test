package responses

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

func newResponsesProbeServer(t *testing.T) *httptest.Server {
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
		if v, ok := body["max_output_tokens"].(float64); ok && v == 0 {
			reject("max_output_tokens")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"pong"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
}

func responsesProbeProfile() *profile.Profile {
	rejected := map[string]bool{
		"responses:probe-temperature-below": true,
		"responses:probe-temperature-above": true,
		"responses:probe-top_p-above":       true,
		"responses:probe-max-tokens-0":      true,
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

func TestResponsesProbesMatchProfile(t *testing.T) {
	server := newResponsesProbeServer(t)
	defer server.Close()
	serverClient := New(server.URL, "test-key", nil, false)
	probes := probeCases(serverClient, responsesProbeProfile())
	if len(probes) != 8 {
		t.Fatalf("probes = %d, want 8", len(probes))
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

func TestResponsesProbeRequestShapes(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"output":[{"type":"message","content":[{"type":"output_text","text":"pong"}]}],"status":"completed","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	checks := map[string]func(t *testing.T, b map[string]any){
		"responses:probe-temperature-0":     func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", 0) },
		"responses:probe-temperature-2":     func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", 2) },
		"responses:probe-temperature-below": func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", -0.1) },
		"responses:probe-temperature-above": func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "temperature", 2.1) },
		"responses:probe-top_p-0":           func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "top_p", 0) },
		"responses:probe-top_p-1":           func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "top_p", 1) },
		"responses:probe-top_p-above":       func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "top_p", 1.1) },
		"responses:probe-max-tokens-0":      func(t *testing.T, b map[string]any) { assertProbeFloat(t, b, "max_output_tokens", 0) },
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

func assertProbeFloat(t *testing.T, body map[string]any, key string, want float64) {
	t.Helper()
	got, ok := body[key].(float64)
	if !ok || got != want {
		t.Errorf("%s = %v, want %v", key, body[key], want)
	}
}

func TestResponsesProbeObservationOnly(t *testing.T) {
	server := newResponsesProbeServer(t)
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	byID := map[string]registry.CompatCase{}
	for _, c := range probeCases(client, nil) {
		if c.Intent() != registry.IntentProbe {
			t.Errorf("%s intent = %q, want probe", c.ID(), c.Intent())
		}
		byID[c.ID()] = c
	}
	accepted := byID["responses:probe-temperature-2"].Run(context.Background(), "m")
	if accepted.Verdict != registry.VerdictInconclusive || !strings.Contains(accepted.Detail, "observed accepted") {
		t.Errorf("accepted observation = %+v, want INCONCLUSIVE observed accepted", accepted)
	}
	rejected := byID["responses:probe-temperature-above"].Run(context.Background(), "m")
	if rejected.Verdict != registry.VerdictInconclusive || !strings.Contains(rejected.Detail, "observed rejected") {
		t.Errorf("rejected observation = %+v, want INCONCLUSIVE observed rejected", rejected)
	}
}
