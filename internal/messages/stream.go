package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync"
	"time"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
	"llm-api-test/internal/sse"
)

// streamEvent is one SSE data payload from a streamed messages request.
type streamEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock *struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		Signature string          `json:"signature"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
	} `json:"content_block"`
	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Message *struct {
		Usage *Usage `json:"usage"`
	} `json:"message"`
	Usage *Usage          `json:"usage"`
	Error json.RawMessage `json:"error"`
}

// blockAccum reconstructs one content block from start/delta/stop events so
// the assistant turn can be replayed in a tool-closure request.
type blockAccum struct {
	Type      string
	Text      string
	Thinking  string
	Signature string
	ID        string
	Name      string
	Input     json.RawMessage
	partial   strings.Builder
}

// raw renders the block in wire shape.
func (b *blockAccum) raw() json.RawMessage {
	var m map[string]any
	switch b.Type {
	case "text":
		m = map[string]any{"type": "text", "text": b.Text}
	case "thinking":
		m = map[string]any{"type": "thinking", "thinking": b.Thinking}
		if b.Signature != "" {
			m["signature"] = b.Signature
		}
	case "tool_use":
		input := b.Input
		if b.partial.Len() > 0 {
			input = json.RawMessage(b.partial.String())
		}
		if len(input) == 0 {
			input = json.RawMessage(`{}`)
		}
		m = map[string]any{"type": "tool_use", "id": b.ID, "name": b.Name, "input": input}
	default:
		return nil
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return out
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

// mergeUsageJSON merges two raw usage objects; keys from incoming overwrite
// keys in existing.
func mergeUsageJSON(existing, incoming json.RawMessage) json.RawMessage {
	if len(incoming) == 0 || string(incoming) == "null" {
		return existing
	}
	var merged map[string]json.RawMessage
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &merged)
	}
	if merged == nil {
		merged = map[string]json.RawMessage{}
	}
	var add map[string]json.RawMessage
	if err := json.Unmarshal(incoming, &add); err != nil {
		return existing
	}
	maps.Copy(merged, add)
	out, err := json.Marshal(merged)
	if err != nil {
		return existing
	}
	return out
}

// mergeUsageTyped keeps non-zero fields from src in dst (message_delta only
// carries output tokens; message_start carries input and cache tokens).
func mergeUsageTyped(dst, src *Usage) *Usage {
	if src == nil {
		return dst
	}
	if dst == nil {
		dst = &Usage{}
	}
	if src.InputTokens != 0 {
		dst.InputTokens = src.InputTokens
	}
	if src.OutputTokens != 0 {
		dst.OutputTokens = src.OutputTokens
	}
	if src.CacheCreationInputTokens != 0 {
		dst.CacheCreationInputTokens = src.CacheCreationInputTokens
	}
	if src.CacheReadInputTokens != 0 {
		dst.CacheReadInputTokens = src.CacheReadInputTokens
	}
	return dst
}

// sendStream sends a streaming request, accumulates content and tool calls,
// and records timing metrics (TTFB, TTFT, per-chunk TPOT).
func (c *Client) sendStream(ctx context.Context, req *Request) (*Result, error) {
	req.Stream = true
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	start := time.Now()
	resp, err := c.doAuth(ctx, body, registry.AuthDefault)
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
	var content, raw strings.Builder
	var prevChunk time.Time
	var usageRaw json.RawMessage
	var terminalMarkers []string
	blocks := map[int]*blockAccum{}
	failed := func(err error, incomplete bool) (*Result, error) {
		m := &res.Metrics
		m.Total = time.Since(start)
		m.TTFB = tr.first
		res.Content = content.String()
		res.Raw = raw.String()
		res.Exchange.Finish = res.Finish
		res.Exchange.Terminal = strings.Join(terminalMarkers, "+")
		res.Exchange.Usage = usageRaw
		res.Exchange.UsageIssues = usageIssues(usageRaw)
		res.Exchange.Raw = res.Raw
		res.Exchange.Incomplete = incomplete
		res.Exchange.Err = err.Error()
		res.Exchange.TimingMS = registry.TimingMSFrom(*m)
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
			break
		}
		raw.Write(ev.Data)
		raw.WriteByte('\n')

		var e streamEvent
		if err := json.Unmarshal(ev.Data, &e); err != nil {
			return failed(fmt.Errorf("decode chunk: %w", err), false)
		}
		switch e.Type {
		case "content_block_start":
			if e.ContentBlock != nil {
				blocks[e.Index] = &blockAccum{
					Type:      e.ContentBlock.Type,
					Text:      e.ContentBlock.Text,
					Thinking:  e.ContentBlock.Thinking,
					Signature: e.ContentBlock.Signature,
					ID:        e.ContentBlock.ID,
					Name:      e.ContentBlock.Name,
					Input:     e.ContentBlock.Input,
				}
			}
		case "content_block_delta":
			if e.Delta == nil {
				continue
			}
			acc := blocks[e.Index]
			switch e.Delta.Type {
			case "text_delta":
				if e.Delta.Text == "" {
					continue
				}
				now := time.Now()
				if res.Metrics.TTFT == 0 {
					res.Metrics.TTFT = now.Sub(start)
				}
				if !prevChunk.IsZero() {
					res.Metrics.TPOTs = append(res.Metrics.TPOTs, now.Sub(prevChunk))
				}
				prevChunk = now
				content.WriteString(e.Delta.Text)
				if acc != nil {
					acc.Text += e.Delta.Text
				}
				res.Metrics.Chunks++
				res.Metrics.ContentBytes += len(e.Delta.Text)
			case "thinking_delta":
				if acc != nil {
					acc.Thinking += e.Delta.Thinking
				}
			case "signature_delta":
				if acc != nil {
					acc.Signature += e.Delta.Signature
				}
			case "input_json_delta":
				if acc != nil {
					acc.partial.WriteString(e.Delta.PartialJSON)
				}
			}
		case "content_block_stop":
			acc := blocks[e.Index]
			if acc == nil {
				continue
			}
			delete(blocks, e.Index)
			if rawBlock := acc.raw(); rawBlock != nil {
				res.Blocks = append(res.Blocks, rawBlock)
			}
			if acc.Type == "tool_use" {
				input := acc.Input
				if acc.partial.Len() > 0 {
					input = json.RawMessage(acc.partial.String())
				}
				res.ToolCalls = append(res.ToolCalls, ToolCall{ID: acc.ID, Name: acc.Name, Input: input})
			}
		case "message_start":
			if e.Message != nil && e.Message.Usage != nil {
				if res.Usage == nil {
					res.Usage = &Usage{}
				}
				*res.Usage = *e.Message.Usage
				if msgRaw := httpx.JSONMember(ev.Data, "message"); msgRaw != nil {
					usageRaw = mergeUsageJSON(usageRaw, httpx.JSONMember(msgRaw, "usage"))
				}
				res.Metrics.PromptTokens = res.Usage.InputTokens
				res.Metrics.CompletionTokens = res.Usage.OutputTokens
			}
		case "message_delta":
			if e.Delta != nil && e.Delta.StopReason != "" {
				res.Finish = e.Delta.StopReason
			}
			if e.Usage != nil {
				res.Usage = mergeUsageTyped(res.Usage, e.Usage)
				usageRaw = mergeUsageJSON(usageRaw, httpx.JSONMember(ev.Data, "usage"))
				res.Metrics.PromptTokens = res.Usage.InputTokens
				res.Metrics.CompletionTokens = res.Usage.OutputTokens
			}
		case "message_stop":
			terminalMarkers = append(terminalMarkers, "message_stop")
		case "error":
			res.Exchange.Error = e.Error
			msg := "stream error event"
			if len(e.Error) > 0 {
				var errObj struct {
					Message string `json:"message"`
				}
				if json.Unmarshal(e.Error, &errObj) == nil && errObj.Message != "" {
					msg = errObj.Message
				}
			}
			return failed(fmt.Errorf("stream error: %s", msg), false)
		}
	}

	m := &res.Metrics
	m.Total = time.Since(start)
	m.TTFB = tr.first
	res.Content = content.String()
	res.Raw = raw.String()
	ex := &res.Exchange
	ex.Finish = res.Finish
	ex.Terminal = strings.Join(terminalMarkers, "+")
	ex.Usage = usageRaw
	ex.UsageIssues = usageIssues(usageRaw)
	ex.Raw = res.Raw
	ex.TimingMS = registry.TimingMSFrom(*m)
	if c.debug != nil {
		httpx.DumpResponse(c.debug, resp, []byte(res.Raw))
	}
	return res, nil
}
