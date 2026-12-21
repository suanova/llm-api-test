package responses

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
)

func multiturnItems(t *testing.T, input any) []map[string]any {
	t.Helper()
	raw, ok := input.([]any)
	if !ok {
		t.Fatalf("input = %#v, want item list", input)
	}
	items := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		m, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("input item = %#v, want object", it)
		}
		items = append(items, m)
	}
	return items
}

func TestMultiturn(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(requests) == 1 {
			if req.Input != cases.MultiturnRememberPrompt {
				t.Errorf("turn 1 input = %#v, want remember prompt", req.Input)
			}
			respStream(w, cases.MultiturnAssistantReply)
			return
		}
		items := multiturnItems(t, req.Input)
		if len(items) != 3 {
			t.Fatalf("turn 2 input items = %d, want 3", len(items))
		}
		if items[0]["role"] != "user" || items[0]["content"] != cases.MultiturnRememberPrompt ||
			items[1]["role"] != "assistant" || items[1]["content"] != cases.MultiturnAssistantReply ||
			items[2]["role"] != "user" || items[2]["content"] != cases.MultiturnRecallPrompt {
			t.Errorf("turn 2 history = %+v", items)
		}
		if req.Temperature == nil || *req.Temperature != 0 {
			t.Errorf("turn 2 temperature = %v, want 0", req.Temperature)
		}
		respStream(w, cases.MultiturnAnswer)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&MultiturnCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass, got: %s", res.Detail)
	}
	if len(res.Exchanges) != 2 {
		t.Errorf("Exchanges = %d, want 2", len(res.Exchanges))
	}
}

func TestMultiturnWrongAnswer(t *testing.T) {
	turn := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		if turn == 1 {
			respStream(w, cases.MultiturnAssistantReply)
			return
		}
		respStream(w, "WRONG")
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&MultiturnCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail for wrong follow-up answer")
	}
	if !strings.Contains(res.Detail, "follow-up answer") {
		t.Errorf("detail = %q, want follow-up answer", res.Detail)
	}
}

func TestMultiturnEmptyFirstTurn(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":0}}}`)
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&MultiturnCase{client: client}).Run(context.Background(), "m")
	if res.Pass() {
		t.Fatal("expected fail for empty first turn")
	}
	if !strings.Contains(res.Detail, "turn 1") {
		t.Errorf("detail = %q, want turn 1", res.Detail)
	}
}

func TestMultiturnRetriesWithoutTemperature(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		req := decodeRequest(t, r)
		switch requests {
		case 1:
			respStream(w, cases.MultiturnAssistantReply)
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"temperature is not supported"}}`)
		default:
			if req.Temperature != nil {
				t.Errorf("retry temperature = %v, want nil", *req.Temperature)
			}
			respStream(w, cases.MultiturnAnswer)
		}
	}))
	defer server.Close()

	client := New(server.URL, "test-key", nil, true)
	res := (&MultiturnCase{client: client}).Run(context.Background(), "m")
	if !res.Pass() {
		t.Fatalf("expected pass after retry, got: %s", res.Detail)
	}
	if requests != 3 {
		t.Errorf("requests = %d, want 3", requests)
	}
}
