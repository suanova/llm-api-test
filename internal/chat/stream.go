package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
	"llm-api-test/internal/sse"
)

// streamToolCall is one tool_calls delta fragment in a chat SSE chunk.
type streamToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// streamChunk is one SSE data payload from a streamed chat completion.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content          string           `json:"content"`
			ReasoningContent string           `json:"reasoning_content"`
			ToolCalls        []streamToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

// timedReader records the elapsed time of the first read, i.e. the time to
// the first byte of the HTTP response body.
type timedReader struct {
	r     io.Reader
	start time.Time
	once  sync.Once
	first time.Duration
}

func (t *timedReader) Read(p []byte) (int, error) {
	t.once.Do(func() { t.first = time.Since(t.start) })
	return t.r.Read(p)
}

// sendStream sends a streaming request, accumulates content and tool calls,
// and records timing metrics (TTFB, TTFT, per-chunk TPOT).
func (c *Client) sendStream(ctx context.Context, req *Request) (*Result, error) {
	req.Stream = true
	if req.StreamOptions == nil {
		// Streamed responses carry usage only on request; evidence and the
		// stream-usage case depend on it.
		req.StreamOptions = &StreamOptions{IncludeUsage: true}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	start := time.Now()
	resp, err := c.oc.DoAuth(ctx, "/chat/completions", body, registry.AuthDefault)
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
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(resp.Body)
		errText := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, httpx.Truncate(string(data), 500))
		res := &Result{Raw: string(data), Exchange: registry.Exchange{
			Request:    body,
			HTTPStatus: resp.StatusCode,
			Raw:        string(data),
			Error:      httpx.JSONMember(data, "error"),
			Err:        errText,
			TimingMS:   registry.TimingMS{TotalMS: time.Since(start).Milliseconds()},
		}}
		return res, errors.New(errText)
	}

	res := &Result{}
	res.Exchange = registry.Exchange{Request: body, HTTPStatus: resp.StatusCode}
	tr := &timedReader{r: resp.Body, start: start}
	parser := sse.NewParser(tr)
	var content, reasoning, raw strings.Builder
	var prevChunk time.Time
	toolCalls := map[int]*ToolCall{}
	var terminalMarkers []string
	// failed builds the result for a mid-stream error. Transport/read errors
	// mark the exchange incomplete; malformed chunks do not. Observed finish,
	// terminal markers, usage issues and tool calls are kept in the evidence.
	failed := func(err error, incomplete bool) (*Result, error) {
		m := &res.Metrics
		m.Total = time.Since(start)
		m.TTFB = tr.first
		res.Content = content.String()
		res.ReasoningContent = reasoning.String()
		res.Raw = raw.String()
		res.ToolCalls = assembleToolCalls(toolCalls)
		ex := &res.Exchange
		ex.Finish = res.Finish
		ex.Terminal = strings.Join(terminalMarkers, "+")
		ex.UsageIssues = usageIssues(ex.Usage)
		ex.Raw = res.Raw
		ex.Incomplete = incomplete
		ex.Err = err.Error()
		ex.TimingMS = registry.TimingMSFrom(*m)
		return res, err
	}
	for {
		ev, err := parser.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return failed(fmt.Errorf("parse stream: %w", err), true)
		}
		if bytes.Equal(ev.Data, []byte("[DONE]")) {
			terminalMarkers = append(terminalMarkers, "DONE")
			break
		}
		raw.Write(ev.Data)
		raw.WriteByte('\n')
		if errObj := httpx.JSONMember(ev.Data, "error"); len(errObj) > 0 && string(errObj) != "null" {
			res.Exchange.Error = errObj
			msg := "stream error event"
			var e struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			}
			if json.Unmarshal(errObj, &e) == nil {
				if e.Message != "" {
					msg = e.Message
				} else if e.Type != "" {
					msg = e.Type
				}
			}
			return failed(fmt.Errorf("stream error: %s", msg), false)
		}
		var ch streamChunk
		if err := json.Unmarshal(ev.Data, &ch); err != nil {
			return failed(fmt.Errorf("decode chunk: %w", err), false)
		}
		if usageRaw := httpx.JSONMember(ev.Data, "usage"); usageRaw != nil {
			res.Exchange.Usage = usageRaw
		}
		if ch.Usage != nil {
			res.Usage = ch.Usage
			res.Metrics.PromptTokens = ch.Usage.PromptTokens
			res.Metrics.CompletionTokens = ch.Usage.CompletionTokens
			res.Metrics.CachedTokens = ch.Usage.cachedTokens()
			res.Metrics.ReasoningTokens = ch.Usage.reasoningTokens()
		}
		if len(ch.Choices) == 0 {
			continue
		}
		choice := ch.Choices[0]
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			res.Finish = *choice.FinishReason
			if !slices.Contains(terminalMarkers, "finish_reason") {
				terminalMarkers = append(terminalMarkers, "finish_reason")
			}
		}
		delta := choice.Delta
		if delta.ReasoningContent != "" {
			reasoning.WriteString(delta.ReasoningContent)
		}
		if delta.Content != "" {
			now := time.Now()
			if res.Metrics.TTFT == 0 {
				res.Metrics.TTFT = now.Sub(start)
			}
			if !prevChunk.IsZero() {
				res.Metrics.TPOTs = append(res.Metrics.TPOTs, now.Sub(prevChunk))
			}
			prevChunk = now
			content.WriteString(delta.Content)
			res.Metrics.Chunks++
			res.Metrics.ContentBytes += len(delta.Content)
		}
		for _, frag := range delta.ToolCalls {
			cur, ok := toolCalls[frag.Index]
			if !ok {
				cur = &ToolCall{}
				toolCalls[frag.Index] = cur
			}
			if cur.ID == "" && frag.ID != "" {
				cur.ID = frag.ID
			}
			if cur.Type == "" && frag.Type != "" {
				cur.Type = frag.Type
			}
			cur.Function.Name += frag.Function.Name
			cur.Function.Arguments += frag.Function.Arguments
		}
	}

	res.ToolCalls = assembleToolCalls(toolCalls)

	m := &res.Metrics
	m.Total = time.Since(start)
	m.TTFB = tr.first
	res.Content = content.String()
	res.ReasoningContent = reasoning.String()
	res.Raw = raw.String()
	ex := &res.Exchange
	ex.Finish = res.Finish
	ex.Terminal = strings.Join(terminalMarkers, "+")
	ex.UsageIssues = usageIssues(ex.Usage)
	ex.Raw = res.Raw
	ex.TimingMS = registry.TimingMSFrom(*m)
	if c.oc.Debug != nil {
		httpx.DumpResponse(c.oc.Debug, resp, []byte(res.Raw))
	}
	return res, nil
}

// assembleToolCalls orders the merged streamed tool calls by their delta
// index.
func assembleToolCalls(toolCalls map[int]*ToolCall) []ToolCall {
	if len(toolCalls) == 0 {
		return nil
	}
	indexes := make([]int, 0, len(toolCalls))
	for idx := range toolCalls {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)
	out := make([]ToolCall, 0, len(indexes))
	for _, idx := range indexes {
		out = append(out, *toolCalls[idx])
	}
	return out
}
