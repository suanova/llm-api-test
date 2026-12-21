package messages

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/cases"
)

func TestMultiturn(t *testing.T) {
	var requests []*Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := decodeRequest(t, r)
		requests = append(requests, req)
		if len(requests) == 1 {
			if len(req.Messages) != 1 || req.Messages[0].Content != cases.MultiturnRememberPrompt {
				t.Errorf("turn 1 messages = %+v, want remember prompt", req.Messages)
			}
			msgStream(w, cases.MultiturnAssistantReply)
			return
		}
		if len(req.Messages) != 3 {
			t.Fatalf("turn 2 messages = %d, want 3", len(req.Messages))
		}
		if req.Messages[0].Content != cases.MultiturnRememberPrompt ||
			req.Messages[1].Role != "assistant" || req.Messages[1].Content != cases.MultiturnAssistantReply ||
			req.Messages[2].Content != cases.MultiturnRecallPrompt {
			t.Errorf("turn 2 history = %+v", req.Messages)
		}
		if req.Temperature == nil || *req.Temperature != 0 {
			t.Errorf("turn 2 temperature = %v, want 0", req.Temperature)
		}
		if req.MaxTokens != 1024 {
			t.Errorf("turn 2 max_tokens = %d, want 1024", req.MaxTokens)
		}
		msgStream(w, cases.MultiturnAnswer)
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
			msgStream(w, cases.MultiturnAssistantReply)
			return
		}
		msgStream(w, "WRONG")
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
		writeSSE(w,
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":0}}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`,
			`{"type":"message_stop"}`)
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
			msgStream(w, cases.MultiturnAssistantReply)
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"temperature is not supported"}}`)
		default:
			if req.Temperature != nil {
				t.Errorf("retry temperature = %v, want nil", *req.Temperature)
			}
			msgStream(w, cases.MultiturnAnswer)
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
