// Package messages implements the Anthropic Messages API format
// (POST /v1/messages): the client, compatibility cases, and the benchmark
// case. It uses the raw wire format (no SDK).
package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"llm-api-test/internal/guard"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// CacheControl marks a system block as cacheable.
type CacheControl struct {
	Type string `json:"type"`
}

// SystemBlock is one system prompt block.
type SystemBlock struct {
	Type         string        `json:"type,omitempty"`
	Text         string        `json:"text,omitempty"`
	CacheControl *CacheControl `json:"cache_control,omitempty"`
}

// Message is a single user/assistant message.
type Message struct {
	Role    string `json:"role"`
	Content any    `json:"content,omitempty"`
}

// Thinking configures extended thinking.
type Thinking struct {
	Type         string `json:"type,omitempty"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

// Tool is a tool definition in the request.
type Tool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"input_schema"`
	CacheControl *CacheControl   `json:"cache_control,omitempty"`
}

// Request is the Messages API request body.
type Request struct {
	Model       string          `json:"model"`
	MaxTokens   int             `json:"max_tokens"`
	System      []SystemBlock   `json:"system,omitempty"`
	Messages    []Message       `json:"messages"`
	Stream      bool            `json:"stream,omitempty"`
	Tools       []Tool          `json:"tools,omitempty"`
	ToolChoice  json.RawMessage `json:"tool_choice,omitempty"`
	Thinking    *Thinking       `json:"thinking,omitempty"`
	Temperature *float64        `json:"temperature,omitempty"`
}

// Usage holds token counts from the response.
type Usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
}

// ContentBlock is one entry in the response content array.
type ContentBlock struct {
	Type  string          `json:"type"` // text | tool_use | thinking
	Text  string          `json:"text,omitempty"`
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
}

// Response is the non-streaming Messages API response body.
type Response struct {
	Content    []ContentBlock `json:"content"`
	Usage      *Usage         `json:"usage"`
	StopReason string         `json:"stop_reason"`
}

// ToolCall is a tool use in the response.
type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// Result is the outcome of one messages request, shared by the compatibility
// cases (content, tool calls) and the benchmark (metrics).
type Result struct {
	Content   string
	ToolCalls []ToolCall
	Blocks    []json.RawMessage
	Usage     *Usage
	Finish    string
	Raw       string
	Metrics   registry.Metrics
	Exchange  registry.Exchange
}

// Client sends messages requests, streamed or not. Unlike the OpenAI
// formats, authentication is via the x-api-key header.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
	debug   io.Writer
	Stream  bool
}

// New creates a messages client.
func New(baseURL, apiKey string, debug io.Writer, stream bool) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{},
		debug:   debug,
		Stream:  stream,
	}
}

// Send posts a messages request.
func (c *Client) Send(ctx context.Context, req *Request) (*Result, error) {
	if c.Stream {
		return c.sendStream(ctx, req)
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	return c.sendPlainBody(ctx, body, registry.AuthDefault)
}

// SendRaw posts a pre-encoded JSON body non-streamed with the given auth
// mode. Negative compatibility cases use it to send malformed requests.
func (c *Client) SendRaw(ctx context.Context, body []byte, auth registry.AuthMode) (*Result, error) {
	return c.sendPlainBody(ctx, body, auth)
}

// do posts the request and returns the raw response.
func (c *Client) do(ctx context.Context, body []byte) (*http.Response, error) {
	return c.doAuth(ctx, body, registry.AuthDefault)
}

// doAuth posts the request with an explicit credential mode.
func (c *Client) doAuth(ctx context.Context, body []byte, auth registry.AuthMode) (*http.Response, error) {
	gctx, release, err := guard.Begin(ctx, body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(httpx.WithClientTrace(gctx), http.MethodPost, c.baseURL+"/messages", bytes.NewReader(body))
	if err != nil {
		if release != nil {
			release()
		}
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	switch auth {
	case registry.AuthDefault:
		httpReq.Header.Set("x-api-key", c.apiKey)
	case registry.AuthInvalid:
		httpReq.Header.Set("x-api-key", registry.InvalidCredential)
	case registry.AuthMissing:
	}
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	if c.debug != nil {
		httpx.DumpRequest(c.debug, httpReq, body)
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		if release != nil {
			release()
		}
		return nil, fmt.Errorf("http: %w", err)
	}
	resp.Body = guard.WrapBody(resp.Body, release)
	return resp, nil
}

// sendPlainBody sends an already-encoded non-streamed request body.
func (c *Client) sendPlainBody(ctx context.Context, body []byte, auth registry.AuthMode) (*Result, error) {
	start := time.Now()
	resp, err := c.doAuth(ctx, body, auth)
	if err != nil {
		res := &Result{Exchange: registry.Exchange{
			Request:    body,
			Incomplete: true,
			Err:        err.Error(),
			TimingMS:   registry.TimingMS{TotalMS: time.Since(start).Milliseconds()},
		}}
		return res, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		res := &Result{Exchange: registry.Exchange{
			Request:    body,
			HTTPStatus: resp.StatusCode,
			Incomplete: true,
			Err:        err.Error(),
			TimingMS:   registry.TimingMS{TotalMS: time.Since(start).Milliseconds()},
		}}
		return res, fmt.Errorf("read body: %w", err)
	}
	if c.debug != nil {
		httpx.DumpResponse(c.debug, resp, data)
	}
	ex := registry.Exchange{
		Request:    body,
		HTTPStatus: resp.StatusCode,
		Raw:        string(data),
		TimingMS:   registry.TimingMS{TotalMS: time.Since(start).Milliseconds()},
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errText := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, httpx.Truncate(string(data), 500))
		ex.Error = httpx.JSONMember(data, "error")
		ex.Err = errText
		return &Result{Raw: string(data), Exchange: ex}, errors.New(errText)
	}
	var out Response
	if err := json.Unmarshal(data, &out); err != nil {
		ex.Err = err.Error()
		return &Result{Raw: string(data), Exchange: ex}, fmt.Errorf("decode response: %w", err)
	}
	res := &Result{Raw: string(data)}
	for _, block := range out.Content {
		switch block.Type {
		case "text":
			res.Content += block.Text
		case "tool_use":
			res.ToolCalls = append(res.ToolCalls, ToolCall{ID: block.ID, Name: block.Name, Input: block.Input})
		}
	}
	if contentRaw := httpx.JSONMember(data, "content"); contentRaw != nil {
		var blocks []json.RawMessage
		if json.Unmarshal(contentRaw, &blocks) == nil {
			res.Blocks = blocks
		}
	}
	if out.Usage != nil {
		res.Usage = out.Usage
		res.Metrics.PromptTokens = out.Usage.InputTokens
		res.Metrics.CompletionTokens = out.Usage.OutputTokens
	}
	res.Finish = out.StopReason
	res.Metrics.Total = time.Since(start)
	ex.Finish = res.Finish
	ex.Terminal = res.Finish
	ex.Usage = httpx.JSONMember(data, "usage")
	ex.UsageIssues = usageIssues(ex.Usage)
	ex.TimingMS = registry.TimingMSFrom(res.Metrics)
	res.Exchange = ex
	return res, nil
}

// usageIssues checks the raw usage object: input_tokens and output_tokens
// must be present non-negative integers; cache token fields, when present,
// must be non-negative integers too.
func usageIssues(raw json.RawMessage) []string {
	var m map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return []string{"usage missing"}
	}
	var issues []string
	check := func(key string, required bool) {
		rawValue, ok := m[key]
		if !ok {
			if required {
				issues = append(issues, key+" missing or not a non-negative integer")
			}
			return
		}
		var n int
		if json.Unmarshal(rawValue, &n) != nil || n < 0 {
			issues = append(issues, key+" missing or not a non-negative integer")
		}
	}
	check("input_tokens", true)
	check("output_tokens", true)
	check("cache_creation_input_tokens", false)
	check("cache_read_input_tokens", false)
	return issues
}

// messagesExchanges returns the single exchange of res, or nil when res is
// nil.
func messagesExchanges(res *Result) []registry.Exchange {
	if res == nil {
		return nil
	}
	return []registry.Exchange{res.Exchange}
}
