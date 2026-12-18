package messages

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

var messagesProbeUserID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// messagesProbeToolChoiceType returns the tool_choice type string.
func messagesProbeToolChoiceType(body map[string]any) string {
	switch v := body["tool_choice"].(type) {
	case string:
		return v
	case map[string]any:
		t, _ := v["type"].(string)
		return t
	}
	return ""
}

// newMessagesProbeServer applies messages probe acceptance rules and emits
// thinking and tool_use content blocks.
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
		if v, ok := body["max_tokens"].(float64); ok && v <= 0 {
			reject("max_tokens")
			return
		}
		if th, ok := body["thinking"].(map[string]any); ok {
			typ, _ := th["type"].(string)
			if typ != "enabled" && typ != "disabled" {
				reject("thinking")
				return
			}
		}
		if oc, ok := body["output_config"].(map[string]any); ok {
			eff, _ := oc["effort"].(string)
			if eff != "low" && eff != "high" && eff != "max" {
				reject("output_config")
				return
			}
		}
		if md, ok := body["metadata"].(map[string]any); ok {
			if uid, ok := md["user_id"].(string); ok && (len(uid) > 512 || !messagesProbeUserID.MatchString(uid)) {
				reject("metadata")
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		thinkingOn := false
		if th, ok := body["thinking"].(map[string]any); ok {
			if typ, _ := th["type"].(string); typ == "enabled" {
				thinkingOn = true
			}
		}
		blocks := []any{}
		if thinkingOn {
			blocks = append(blocks, map[string]any{"type": "thinking", "thinking": "thinking"})
		}
		toolName := ""
		if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
			if tm, ok := tools[0].(map[string]any); ok {
				toolName, _ = tm["name"].(string)
			}
		}
		stopReason := "end_turn"
		if toolName != "" && messagesProbeToolChoiceType(body) != "none" {
			input := map[string]any{"code": "probe", "count": 1, "ok": true}
			if toolName == "get_weather" {
				input = map[string]any{"location": "Shanghai"}
			}
			blocks = append(blocks, map[string]any{"type": "tool_use", "id": "tu1", "name": toolName, "input": input})
			stopReason = "tool_use"
		} else {
			blocks = append(blocks, map[string]any{"type": "text", "text": "pong"})
		}
		out, _ := json.Marshal(map[string]any{
			"content":     blocks,
			"stop_reason": stopReason,
			"usage":       map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
		w.Write(out)
	}))
}

func messagesProbeProfile() *profile.Profile {
	rejected := map[string]bool{
		"messages:probe-temperature-below":               true,
		"messages:probe-temperature-above":               true,
		"messages:probe-top_p-above":                     true,
		"messages:probe-stop-17":                         true,
		"messages:probe-max-tokens-0":                    true,
		"messages:probe-output-config-effort-invalid":    true,
		"messages:probe-compat-metadata-user-id-invalid": true,
		"messages:probe-max-tokens-below":                true,
	}
	facts := map[string]map[string]string{
		"messages:probe-thinking-disabled":         {"reasoning_present": "false"},
		"messages:probe-thinking-enabled":          {"reasoning_present": "true"},
		"messages:probe-thinking-budget-ignored":   {"reasoning_present": "true"},
		"messages:probe-output-config-effort-low":  {"reasoning_present": "true"},
		"messages:probe-output-config-effort-high": {"reasoning_present": "true"},
		"messages:probe-output-config-effort-max":  {"reasoning_present": "true"},
		"messages:probe-tool-choice-none":          {"tool_call_present": "false"},
		"messages:probe-tool-choice-any":           {"tool_call_present": "true"},
		"messages:probe-tool-choice-named":         {"tool_call_present": "true"},
	}
	probes := map[string]profile.ProbeObservation{}
	for _, c := range probeCases(New("http://unused", "k", nil, false), nil) {
		obs := profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}
		if rejected[c.ID()] {
			obs.Outcome = profile.OutcomeRejected
			obs.HTTPStatus = 400
		}
		if f, ok := facts[c.ID()]; ok {
			obs.Facts = f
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
	if len(probes) != 30 {
		t.Fatalf("probes = %d, want 30", len(probes))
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
		"messages:probe-thinking-enabled": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["type"] != "enabled" {
				t.Errorf("thinking = %#v, want enabled", b["thinking"])
			}
		},
		"messages:probe-thinking-budget-ignored": func(t *testing.T, b map[string]any) {
			th, _ := b["thinking"].(map[string]any)
			if th["budget_tokens"] != float64(1) {
				t.Errorf("thinking = %#v, want budget_tokens 1", b["thinking"])
			}
		},
		"messages:probe-output-config-effort-high": func(t *testing.T, b map[string]any) {
			oc, _ := b["output_config"].(map[string]any)
			if oc["effort"] != "high" {
				t.Errorf("output_config = %#v, want effort high", b["output_config"])
			}
		},
		"messages:probe-tool-choice-named": func(t *testing.T, b map[string]any) {
			tc, _ := b["tool_choice"].(map[string]any)
			if tc["type"] != "tool" || tc["name"] != "record" {
				t.Errorf("tool_choice = %#v, want tool record", b["tool_choice"])
			}
		},
		"messages:probe-compat-top-k": func(t *testing.T, b map[string]any) {
			assertMessagesProbeFloat(t, b, "top_k", 3)
		},
		"messages:probe-compat-metadata-user-id": func(t *testing.T, b map[string]any) {
			md, _ := b["metadata"].(map[string]any)
			if md["user_id"] != "probe" {
				t.Errorf("metadata = %#v, want user_id probe", b["metadata"])
			}
		},
		"messages:probe-compat-metadata-user-id-invalid": func(t *testing.T, b map[string]any) {
			md, _ := b["metadata"].(map[string]any)
			if md["user_id"] != "bad user@id" {
				t.Errorf("metadata = %#v, want invalid user_id", b["metadata"])
			}
		},
		"messages:probe-max-tokens-below": func(t *testing.T, b map[string]any) {
			assertMessagesProbeFloat(t, b, "max_tokens", -1)
		},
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

func TestMessagesProbeThinkingFactMismatch(t *testing.T) {
	// Server accepts the request but never returns a thinking block.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer server.Close()
	client := New(server.URL, "test-key", nil, false)
	for _, c := range probeCases(client, messagesProbeProfile()) {
		if c.ID() != "messages:probe-thinking-enabled" {
			continue
		}
		res := c.Run(context.Background(), "m")
		if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "fact reasoning_present") {
			t.Errorf("res = %+v, want FAIL fact reasoning_present", res)
		}
		return
	}
	t.Fatal("messages:probe-thinking-enabled not found")
}
