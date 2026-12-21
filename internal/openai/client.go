// Package openai is the shared HTTP plumbing for the OpenAI chat and
// responses API formats: auth header, --http-debug dumps, and response body
// handling. It deliberately avoids the official SDK so we exercise the real
// wire format.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"llm-api-test/internal/guard"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// Client posts to OpenAI-compatible endpoints.
type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
	// Debug, if non-nil, receives a human-readable dump of each request and
	// response. Sensitive headers are redacted.
	Debug io.Writer
}

// New creates a client. There is no HTTP client timeout: streaming responses
// can take a long time, so callers bound requests via context.
func New(baseURL, apiKey string, debug io.Writer) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		HTTP:    &http.Client{},
		Debug:   debug,
	}
}

// Do posts a pre-encoded JSON body to baseURL+path and returns the raw
// response. The caller owns reading and closing the body (streaming reads it
// incrementally). The request is dumped to Debug when set.
func (c *Client) Do(ctx context.Context, path string, body []byte) (*http.Response, error) {
	return c.DoAuth(ctx, path, body, registry.AuthDefault)
}

// DoAuth is Do with an explicit credential mode: AuthDefault uses the
// configured API key, AuthInvalid sends a wrong key, AuthMissing omits the
// Authorization header.
func (c *Client) DoAuth(ctx context.Context, path string, body []byte, auth registry.AuthMode) (*http.Response, error) {
	gctx, release, err := guard.Begin(ctx, body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(httpx.WithClientTrace(gctx), http.MethodPost, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		if release != nil {
			release()
		}
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	switch auth {
	case registry.AuthDefault:
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	case registry.AuthInvalid:
		httpReq.Header.Set("Authorization", "Bearer "+registry.InvalidCredential)
	case registry.AuthMissing:
	}

	if c.Debug != nil {
		httpx.DumpRequest(c.Debug, httpReq, body)
	}

	resp, err := c.HTTP.Do(httpReq)
	if err != nil {
		if release != nil {
			release()
		}
		return nil, fmt.Errorf("http: %w", err)
	}
	resp.Body = guard.WrapBody(resp.Body, release)
	return resp, nil
}

// PostJSON posts body to baseURL+path and reads the whole response. The
// caller checks the status code (non-2xx responses are returned, not errors).
func (c *Client) PostJSON(ctx context.Context, path string, body any) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, fmt.Errorf("encode request: %w", err)
	}
	return c.PostJSONRaw(ctx, path, raw, registry.AuthDefault)
}

// PostJSONRaw is PostJSON with an already-encoded body and an explicit
// credential mode.
func (c *Client) PostJSONRaw(ctx context.Context, path string, raw []byte, auth registry.AuthMode) (int, []byte, error) {
	resp, err := c.DoAuth(ctx, path, raw, auth)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("read body: %w", err)
	}
	if c.Debug != nil {
		httpx.DumpResponse(c.Debug, resp, data)
	}
	return resp.StatusCode, data, nil
}
