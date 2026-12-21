package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"llm-api-test/internal/guard"
	"llm-api-test/internal/registry"
)

func TestDoAuthModes(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	c := New(srv.URL, "test-key", nil)
	tests := []struct {
		auth registry.AuthMode
		want string
	}{
		{registry.AuthDefault, "Bearer test-key"},
		{registry.AuthInvalid, "Bearer invalid-test-credential"},
		{registry.AuthMissing, ""},
	}
	for _, tc := range tests {
		resp, err := c.DoAuth(context.Background(), "/x", []byte(`{}`), tc.auth)
		if err != nil {
			t.Fatalf("auth %d: %v", tc.auth, err)
		}
		resp.Body.Close()
		if got != tc.want {
			t.Errorf("auth %d: Authorization = %q, want %q", tc.auth, got, tc.want)
		}
	}
}

func TestPostJSONRaw(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"raw":true}` {
			t.Errorf("body = %q, want exact raw body", b)
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization = %q, want absent for AuthMissing", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusTeapot)
		io.WriteString(w, "teapot")
	}))
	defer srv.Close()

	c := New(srv.URL, "k", nil)
	status, data, err := c.PostJSONRaw(context.Background(), "/x", []byte(`{"raw":true}`), registry.AuthMissing)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusTeapot {
		t.Errorf("status = %d, want 418", status)
	}
	if string(data) != "teapot" {
		t.Errorf("data = %q, want teapot", data)
	}
}

func TestDoAuthGuardLimits(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	c := New(srv.URL, "k", nil)
	ctx := guard.WithContext(context.Background(), guard.New(guard.Limits{MaxRequests: 1}))
	resp, err := c.DoAuth(ctx, "/x", []byte(`{"max_tokens":16}`), registry.AuthDefault)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	resp.Body.Close()
	if _, err := c.DoAuth(ctx, "/x", []byte(`{"max_tokens":16}`), registry.AuthDefault); err == nil || !strings.Contains(err.Error(), "guard: request limit") {
		t.Fatalf("second request error = %v, want guard request limit", err)
	}
	if hits != 1 {
		t.Errorf("server hits = %d, want 1", hits)
	}

	capCtx := guard.WithContext(context.Background(), guard.New(guard.Limits{MaxOutputTokens: 8}))
	if _, err := c.Do(capCtx, "/x", []byte(`{"max_tokens":9}`)); err == nil || !strings.Contains(err.Error(), "guard: request output cap") {
		t.Fatalf("over-cap request error = %v, want guard output cap", err)
	}
	if hits != 1 {
		t.Errorf("server hits after over-cap request = %d, want 1", hits)
	}
}

func TestDoAuthGuardTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	defer close(release)

	c := New(srv.URL, "k", nil)
	ctx := guard.WithContext(context.Background(), guard.New(guard.Limits{TimeoutSeconds: 1}))
	start := time.Now()
	_, err := c.DoAuth(ctx, "/x", []byte(`{}`), registry.AuthDefault)
	if err == nil {
		t.Fatal("request error = nil, want timeout")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("request took %s, want about 1s timeout", elapsed)
	}
	if !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Errorf("error = %v, want context deadline exceeded", err)
	}
}
