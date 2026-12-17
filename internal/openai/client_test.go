package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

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
