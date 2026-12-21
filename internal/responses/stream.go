package responses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
	"llm-api-test/internal/sse"
)

// streamEvent is one SSE data payload from a streamed responses request.
type streamEvent struct {
	Type      string `json:"type"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	Delta     string `json:"delta"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Item      *struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"item"`
	Response *struct {
		Status string `json:"status"`
		Usage  *Usage `json:"usage"`
		Error  *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"response"`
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
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	start := time.Now()
	resp, err := c.oc.DoAuth(ctx, "/responses", body, registry.AuthDefault)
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
	var terminalMarkers []string
	failed := func(err error, incomplete bool) (*Result, error) {
		m := &res.Metrics
		m.Total = time.Since(start)
		m.TTFB = tr.first
		res.Content = content.String()
		res.Raw = raw.String()
		res.Exchange.Finish = res.Finish
		res.Exchange.Terminal = strings.Join(terminalMarkers, "+")
		res.Exchange.Raw = res.Raw
		res.Exchange.Incomplete = incomplete
		res.Exchange.Err = err.Error()
		res.Exchange.UsageIssues = usageIssues(res.Exchange.Usage)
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
		if errObj := httpx.JSONMember(ev.Data, "error"); errObj != nil {
			res.Exchange.Error = errObj
		}

		var e streamEvent
		if err := json.Unmarshal(ev.Data, &e); err != nil {
			return failed(fmt.Errorf("decode chunk: %w", err), false)
		}
		switch e.Type {
		case "error":
			msg := e.Message
			if msg == "" {
				msg = e.Code
			}
			if msg == "" && len(res.Exchange.Error) > 0 {
				var errObj struct {
					Message string `json:"message"`
					Type    string `json:"type"`
				}
				if json.Unmarshal(res.Exchange.Error, &errObj) == nil {
					if errObj.Message != "" {
						msg = errObj.Message
					} else if errObj.Type != "" {
						msg = errObj.Type
					}
				}
			}
			if msg == "" {
				msg = "stream error event"
			}
			return failed(fmt.Errorf("stream error: %s", msg), false)
		case "response.output_text.delta":
			if e.Delta == "" {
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
			content.WriteString(e.Delta)
			res.Metrics.Chunks++
			res.Metrics.ContentBytes += len(e.Delta)
		case "response.output_item.done":
			if itemRaw := httpx.JSONMember(ev.Data, "item"); itemRaw != nil {
				res.OutputItems = append(res.OutputItems, itemRaw)
			}
			// The completed item is the authoritative source of the function
			// call name: function_call_arguments.done only carries arguments.
			if e.Item != nil && e.Item.Type == "function_call" {
				res.ToolCalls = append(res.ToolCalls, ToolCall{CallID: e.Item.CallID, Name: e.Item.Name, Arguments: e.Item.Arguments})
			}
		case "response.completed":
			terminalMarkers = append(terminalMarkers, "response.completed")
			if e.Response != nil {
				res.Finish = e.Response.Status
				if e.Response.Usage != nil {
					res.Usage = e.Response.Usage
					res.Metrics.PromptTokens = e.Response.Usage.InputTokens
					res.Metrics.CompletionTokens = e.Response.Usage.OutputTokens
				}
				if respRaw := httpx.JSONMember(ev.Data, "response"); respRaw != nil {
					res.Exchange.Usage = httpx.JSONMember(respRaw, "usage")
				}
			}
		case "response.incomplete":
			terminalMarkers = append(terminalMarkers, "response.incomplete")
			if e.Response != nil {
				if e.Response.Status != "" {
					res.Finish = e.Response.Status
				} else {
					res.Finish = "incomplete"
				}
				if e.Response.Usage != nil {
					res.Usage = e.Response.Usage
					res.Metrics.PromptTokens = e.Response.Usage.InputTokens
					res.Metrics.CompletionTokens = e.Response.Usage.OutputTokens
				}
				if respRaw := httpx.JSONMember(ev.Data, "response"); respRaw != nil {
					res.Exchange.Usage = httpx.JSONMember(respRaw, "usage")
				}
			}
		case "response.failed":
			// A failed generation is reported in-band under an HTTP 200, so it
			// never trips the status check above. Surface it here rather than
			// returning empty output as if the request had succeeded.
			if respRaw := httpx.JSONMember(ev.Data, "response"); respRaw != nil {
				res.Exchange.Error = httpx.JSONMember(respRaw, "error")
			}
			if e.Response != nil && e.Response.Error != nil {
				return failed(fmt.Errorf("response failed: %s: %s",
					e.Response.Error.Code, e.Response.Error.Message), false)
			}
			return failed(errors.New("response failed"), false)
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
	ex.UsageIssues = usageIssues(ex.Usage)
	ex.Raw = res.Raw
	ex.TimingMS = registry.TimingMSFrom(*m)
	if c.oc.Debug != nil {
		httpx.DumpResponse(c.oc.Debug, resp, []byte(res.Raw))
	}
	return res, nil
}
