// Package responses implements the OpenAI Responses API format
// (POST /responses): the client, compatibility cases, and the benchmark case.
// It deliberately avoids the official SDK so we exercise the real wire format.
package responses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/openai"
	"llm-api-test/internal/registry"
)

// Tool is a tool definition in the request.
type Tool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// Reasoning configures reasoning behavior.
type Reasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// Text configures the text response format.
type Text struct {
	Verbosity string          `json:"verbosity,omitempty"`
	Format    json.RawMessage `json:"format,omitempty"`
}

// Request is the Responses API request body.
type Request struct {
	Model           string     `json:"model"`
	Input           any        `json:"input"`
	Instructions    *string    `json:"instructions,omitempty"`
	Stream          bool       `json:"stream,omitempty"`
	Tools           []Tool     `json:"tools,omitempty"`
	ToolChoice      string     `json:"tool_choice,omitempty"`
	Reasoning       *Reasoning `json:"reasoning,omitempty"`
	Text            *Text      `json:"text,omitempty"`
	PromptCacheKey  string     `json:"prompt_cache_key,omitempty"`
	Temperature     *float64   `json:"temperature,omitempty"`
	MaxOutputTokens *int       `json:"max_output_tokens,omitempty"`
}

// InputTokensDetails reports the cached share of input tokens.
type InputTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
}

// Usage holds token counts from the response.
type Usage struct {
	InputTokens        int                 `json:"input_tokens"`
	OutputTokens       int                 `json:"output_tokens"`
	InputTokensDetails *InputTokensDetails `json:"input_tokens_details,omitempty"`
}

// OutputItem is one entry in the response output array.
type OutputItem struct {
	Type    string `json:"type"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	ID        string `json:"id"`
	CallID    string `json:"call_id"`
}

// Response is the non-streaming Responses API response body.
type Response struct {
	Output []OutputItem `json:"output"`
	Usage  *Usage       `json:"usage"`
	Status string       `json:"status"`
}

// ToolCall is a function call in the response.
type ToolCall struct {
	CallID    string
	Name      string
	Arguments string
}

// Result is the outcome of one responses request, shared by the compatibility
// cases (content, tool calls) and the benchmark (metrics).
type Result struct {
	Content     string
	ToolCalls   []ToolCall
	OutputItems []json.RawMessage
	Usage       *Usage
	Finish      string
	Raw         string
	Metrics     registry.Metrics
	Exchange    registry.Exchange
}

// Client sends responses requests, streamed or not.
type Client struct {
	oc     *openai.Client
	Stream bool
}

// New creates a responses client.
func New(baseURL, apiKey string, debug io.Writer, stream bool) *Client {
	return &Client{oc: openai.New(baseURL, apiKey, debug), Stream: stream}
}

// Send posts a responses request.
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

// sendPlainBody sends an already-encoded non-streamed request body.
func (c *Client) sendPlainBody(ctx context.Context, body []byte, auth registry.AuthMode) (*Result, error) {
	start := time.Now()
	status, data, err := c.oc.PostJSONRaw(ctx, "/responses", body, auth)
	if err != nil {
		res := &Result{Exchange: registry.Exchange{
			Request:    body,
			Incomplete: true,
			Err:        err.Error(),
			TimingMS:   registry.TimingMS{TotalMS: time.Since(start).Milliseconds()},
		}}
		return res, err
	}
	res := &Result{Raw: string(data)}
	ex := registry.Exchange{
		Request:    body,
		HTTPStatus: status,
		Raw:        string(data),
		TimingMS:   registry.TimingMS{TotalMS: time.Since(start).Milliseconds()},
	}
	if status < 200 || status >= 300 {
		errText := fmt.Sprintf("HTTP %d: %s", status, httpx.Truncate(string(data), 500))
		ex.Error = httpx.JSONMember(data, "error")
		ex.Err = errText
		res.Exchange = ex
		return res, errors.New(errText)
	}
	var out Response
	if err := json.Unmarshal(data, &out); err != nil {
		ex.Err = err.Error()
		res.Exchange = ex
		return res, fmt.Errorf("decode response: %w", err)
	}
	for _, item := range out.Output {
		switch item.Type {
		case "message":
			for _, block := range item.Content {
				if block.Type == "output_text" {
					res.Content += block.Text
				}
			}
		case "function_call":
			res.ToolCalls = append(res.ToolCalls, ToolCall{CallID: item.CallID, Name: item.Name, Arguments: item.Arguments})
		}
	}
	if outRaw := httpx.JSONMember(data, "output"); outRaw != nil {
		var items []json.RawMessage
		if json.Unmarshal(outRaw, &items) == nil {
			res.OutputItems = items
		}
	}
	if out.Usage != nil {
		res.Usage = out.Usage
		res.Metrics.PromptTokens = out.Usage.InputTokens
		res.Metrics.CompletionTokens = out.Usage.OutputTokens
	}
	res.Finish = out.Status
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
// must be present non-negative integers.
func usageIssues(raw json.RawMessage) []string {
	var m map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return []string{"usage missing"}
	}
	var issues []string
	for _, key := range []string{"input_tokens", "output_tokens"} {
		rawValue, ok := m[key]
		if ok {
			var n int
			if json.Unmarshal(rawValue, &n) == nil && n >= 0 {
				continue
			}
		}
		issues = append(issues, key+" missing or not a non-negative integer")
	}
	return issues
}

// responsesExchanges returns the single exchange of res, or nil when res is
// nil.
func responsesExchanges(res *Result) []registry.Exchange {
	if res == nil {
		return nil
	}
	return []registry.Exchange{res.Exchange}
}
