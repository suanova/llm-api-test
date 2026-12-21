// Package chat implements the OpenAI Chat Completions API format
// (POST /v1/chat/completions): the client, compatibility cases, and the
// benchmark case. It deliberately avoids the official SDK so we exercise the
// real wire format.
package chat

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

// Message is a single chat message.
type Message struct {
	Role             string     `json:"role"`
	Content          string     `json:"content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
}

// ToolCall is a tool call in an assistant response.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// Tool is a tool definition in the request.
type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction is the function part of a tool definition.
type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// StreamOptions asks the provider to account usage in streamed responses.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// Thinking configures extended thinking.
type Thinking struct {
	Type string `json:"type,omitempty"`
}

// Request is the Chat Completions request body.
type Request struct {
	Model               string          `json:"model"`
	Messages            []Message       `json:"messages"`
	Stream              bool            `json:"stream,omitempty"`
	StreamOptions       *StreamOptions  `json:"stream_options,omitempty"`
	Tools               []Tool          `json:"tools,omitempty"`
	ToolChoice          string          `json:"tool_choice,omitempty"`
	ResponseFormat      json.RawMessage `json:"response_format,omitempty"`
	Seed                *int            `json:"seed,omitempty"`
	Temperature         *float64        `json:"temperature,omitempty"`
	MaxTokens           *int            `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int            `json:"max_completion_tokens,omitempty"`
	ReasoningEffort     string          `json:"reasoning_effort,omitempty"`
	Thinking            *Thinking       `json:"thinking,omitempty"`
}

// Usage holds token counts from the response.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	// PromptTokensDetails is the OpenAI-standard automatic-cache field.
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details,omitempty"`
	// CompletionTokensDetails breaks down the completion tokens; reasoning
	// models report their (often cap-consuming) reasoning share here.
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details,omitempty"`
	// PromptCacheHitTokens/MissTokens is the DeepSeek-style cache pair;
	// DeepSeek reports these instead of prompt_tokens_details.
	PromptCacheHitTokens  int `json:"prompt_cache_hit_tokens,omitempty"`
	PromptCacheMissTokens int `json:"prompt_cache_miss_tokens,omitempty"`
}

// cachedTokens returns the number of prompt tokens served from cache,
// preferring the OpenAI-standard prompt_tokens_details pair over the
// DeepSeek-style prompt_cache_hit_tokens.
func (u *Usage) cachedTokens() int {
	if u.PromptTokensDetails != nil {
		return u.PromptTokensDetails.CachedTokens
	}
	if u.PromptCacheHitTokens > 0 {
		return u.PromptCacheHitTokens
	}
	return 0
}

// reasoningTokens returns the reasoning share of the completion tokens, when
// the provider reports it (reasoning models).
func (u *Usage) reasoningTokens() int {
	if u.CompletionTokensDetails != nil {
		return u.CompletionTokensDetails.ReasoningTokens
	}
	return 0
}

// Response is the non-streaming Chat Completions response body.
type Response struct {
	Choices []struct {
		Message struct {
			Content          string     `json:"content"`
			ReasoningContent string     `json:"reasoning_content"`
			ToolCalls        []ToolCall `json:"tool_calls"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

// Result is the outcome of one chat completion request, shared by the
// compatibility cases (content, tool calls) and the benchmark (metrics).
type Result struct {
	Content          string
	ReasoningContent string
	ToolCalls        []ToolCall
	Usage            *Usage
	Finish           string
	Raw              string
	Metrics          registry.Metrics
	Exchange         registry.Exchange
}

// Client sends chat completion requests, streamed or not.
type Client struct {
	oc     *openai.Client
	Stream bool
}

// New creates a chat client.
func New(baseURL, apiKey string, debug io.Writer, stream bool) *Client {
	return &Client{oc: openai.New(baseURL, apiKey, debug), Stream: stream}
}

// Send posts a chat completion request.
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
	status, data, err := c.oc.PostJSONRaw(ctx, "/chat/completions", body, auth)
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
	if len(out.Choices) > 0 {
		res.Content = out.Choices[0].Message.Content
		res.ReasoningContent = out.Choices[0].Message.ReasoningContent
		res.ToolCalls = out.Choices[0].Message.ToolCalls
		if out.Choices[0].FinishReason != nil {
			res.Finish = *out.Choices[0].FinishReason
		}
	}
	if out.Usage != nil {
		res.Usage = out.Usage
		res.Metrics.PromptTokens = out.Usage.PromptTokens
		res.Metrics.CompletionTokens = out.Usage.CompletionTokens
		res.Metrics.CachedTokens = out.Usage.cachedTokens()
		res.Metrics.ReasoningTokens = out.Usage.reasoningTokens()
	}
	res.Metrics.Total = time.Since(start)
	ex.Finish = res.Finish
	ex.Terminal = res.Finish
	ex.Usage = httpx.JSONMember(data, "usage")
	ex.UsageIssues = usageIssues(ex.Usage)
	ex.TimingMS = registry.TimingMSFrom(res.Metrics)
	res.Exchange = ex
	return res, nil
}

// usageIssues checks the raw usage object: prompt_tokens, completion_tokens
// and total_tokens must be present non-negative integers, and the first two
// must sum to total_tokens.
func usageIssues(raw json.RawMessage) []string {
	var m map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return []string{"usage missing"}
	}
	intval := func(key string) (int, bool) {
		rawValue, ok := m[key]
		if !ok {
			return 0, false
		}
		var n int
		if err := json.Unmarshal(rawValue, &n); err != nil || n < 0 {
			return 0, false
		}
		return n, true
	}
	var issues []string
	for _, key := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		if _, ok := intval(key); !ok {
			issues = append(issues, key+" missing or not a non-negative integer")
		}
	}
	prompt, okPrompt := intval("prompt_tokens")
	completion, okCompletion := intval("completion_tokens")
	total, okTotal := intval("total_tokens")
	if okPrompt && okCompletion && okTotal && prompt+completion != total {
		issues = append(issues, fmt.Sprintf("total_tokens (%d) != prompt_tokens (%d) + completion_tokens (%d)", total, prompt, completion))
	}
	return issues
}

// chatExchanges returns the single exchange of res, or nil when res is nil.
func chatExchanges(res *Result) []registry.Exchange {
	if res == nil {
		return nil
	}
	return []registry.Exchange{res.Exchange}
}
