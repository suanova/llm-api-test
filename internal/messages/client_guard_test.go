package messages

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"llm-api-test/internal/guard"
	"llm-api-test/internal/registry"
)

func TestDoAuthGuardLimits(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	c := New(srv.URL, "k", nil, false)
	ctx := guard.WithContext(context.Background(), guard.New(guard.Limits{MaxRequests: 1}))
	resp, err := c.doAuth(ctx, []byte(`{"max_tokens":16}`), registry.AuthDefault)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	resp.Body.Close()
	if _, err := c.doAuth(ctx, []byte(`{"max_tokens":16}`), registry.AuthDefault); err == nil || !strings.Contains(err.Error(), "guard: request limit") {
		t.Fatalf("second request error = %v, want guard request limit", err)
	}
	if hits != 1 {
		t.Errorf("server hits = %d, want 1", hits)
	}

	capCtx := guard.WithContext(context.Background(), guard.New(guard.Limits{MaxOutputTokens: 8}))
	if _, err := c.doAuth(capCtx, []byte(`{"max_tokens":9}`), registry.AuthDefault); err == nil || !strings.Contains(err.Error(), "guard: request output cap") {
		t.Fatalf("over-cap request error = %v, want guard output cap", err)
	}
	if hits != 1 {
		t.Errorf("server hits after over-cap request = %d, want 1", hits)
	}
}
