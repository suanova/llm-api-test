package responses

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"llm-api-test/internal/registry"
)

func TestSemanticCaseRequests(t *testing.T) {
	tests := []struct {
		kind    registry.SemanticKind
		content string
		check   func(t *testing.T, body map[string]any)
	}{
		{registry.SemanticReasoningLow, "5268", func(t *testing.T, body map[string]any) {
			rs, _ := body["reasoning"].(map[string]any)
			if rs["effort"] != "low" || body["max_output_tokens"] != float64(4096) {
				t.Errorf("reasoning low body = %v", body)
			}
		}},
		{registry.SemanticReasoningHigh, "5268", func(t *testing.T, body map[string]any) {
			rs, _ := body["reasoning"].(map[string]any)
			if rs["effort"] != "high" || body["max_output_tokens"] != float64(4096) {
				t.Errorf("reasoning high body = %v", body)
			}
		}},
		{registry.SemanticTemperatureZero, "delta", func(t *testing.T, body map[string]any) {
			rs, _ := body["reasoning"].(map[string]any)
			if body["temperature"] != float64(0) || rs["effort"] != "none" || body["max_output_tokens"] != float64(32) {
				t.Errorf("temperature 0 body = %v", body)
			}
		}},
		{registry.SemanticTemperatureHigh, "delta", func(t *testing.T, body map[string]any) {
			if body["temperature"] != 1.0 {
				t.Errorf("temperature high body = %v", body)
			}
			if _, ok := body["top_p"]; ok {
				t.Error("temperature high must not set top_p")
			}
		}},
		{registry.SemanticTopPLow, "delta", func(t *testing.T, body map[string]any) {
			if body["temperature"] != 1.0 || body["top_p"] != 0.01 {
				t.Errorf("top_p low body = %v", body)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(string(tc.kind), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Fatalf("decode body: %v", err)
				}
				tc.check(t, body)
				json.NewEncoder(w).Encode(map[string]any{
					"output": []any{map[string]any{"type": "message", "content": []any{
						map[string]any{"type": "output_text", "text": tc.content},
					}}},
					"status": "completed",
					"usage":  map[string]any{"input_tokens": 10, "output_tokens": 12},
				})
			}))
			defer srv.Close()
			sc := &SemanticCase{client: New(srv.URL, "k", nil, false)}
			res := sc.RunSemantic(context.Background(), "m", registry.SemanticRequest{Kind: tc.kind, Prompt: "p"})
			if res.Err != nil {
				t.Fatalf("RunSemantic error = %v", res.Err)
			}
			if res.Content != tc.content || res.Exchange.HTTPStatus != 200 {
				t.Errorf("result = %+v, want content %q HTTP 200", res, tc.content)
			}
		})
	}
}
