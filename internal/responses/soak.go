package responses

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
	"llm-api-test/internal/sse"
)

// SoakCase runs one streamed responses request per soak turn and classifies
// every failure mode (design.md "soak"). Turns carry no history: each is an
// independent request that must stream to a terminal event.
type SoakCase struct {
	client *Client
}

func (c *SoakCase) ID() string   { return "responses:soak" }
func (c *SoakCase) Desc() string { return "POST /responses stream stability over a long run" }

// RunTurn runs one streamed request and returns its classification. The
// stream must end with response.completed or response.incomplete (normal
// terminal states: a long turn capped by max_output_tokens reports
// response.incomplete). response.failed and error events are failures; EOF
// before a terminal event is a mid-stream cut. When no stream event arrives
// for stall, the request is torn down and the turn is classified as stalled.
func (c *SoakCase) RunTurn(ctx context.Context, model string, long bool, stall time.Duration) *registry.SoakTurn {
	tr := &registry.SoakTurn{Long: long}
	trace := httpx.NewConnTrace()
	defer func() { tr.Conn = trace.Snapshot() }()
	maxTokens := 64
	prompt := cases.SoakShortPrompt
	if long {
		maxTokens = 512
		prompt = cases.SoakLongPrompt
	}
	body, err := json.Marshal(&Request{
		Model:           model,
		Input:           prompt,
		Stream:          true,
		MaxOutputTokens: &maxTokens,
	})
	if err != nil {
		tr.Class = registry.SoakOther
		tr.Err = err
		return tr
	}
	start := time.Now()
	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()
	reqCtx = httpx.WithConnTrace(reqCtx, trace)
	resp, err := c.client.oc.Do(reqCtx, "/responses", body)
	if err != nil {
		tr.Class = cases.SoakNetClass(err)
		tr.Err = err
		return tr
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(resp.Body)
		tr.Class = cases.SoakHTTPClass(resp.StatusCode)
		tr.Err = fmt.Errorf("HTTP %d: %s", resp.StatusCode, httpx.Truncate(string(data), 500))
		tr.Total = time.Since(start)
		return tr
	}

	// Read the stream to a terminal event under a no-data watchdog.
	var stalled atomic.Bool
	reset, stop := cases.StreamStallGuard(stall, func() {
		stalled.Store(true)
		cancelReq() // interrupt the blocked read
	})
	defer stop()

	complete := false
	parser := sse.NewParser(resp.Body)
	for {
		ev, err := parser.Next()
		if err != nil {
			if err == io.EOF || complete {
				break // clean end, or teardown noise after a terminal event
			}
			if stalled.Load() {
				tr.Class = registry.SoakStall
				tr.Err = fmt.Errorf("no data for %s", stall)
			} else if ctx.Err() != nil {
				tr.Class = registry.SoakTimeout
				tr.Err = ctx.Err()
			} else {
				// The response started but the wire broke before a terminal
				// event: a mid-stream cut, not a connect failure.
				tr.Class = registry.SoakDropped
				tr.Err = fmt.Errorf("stream cut before a terminal event: %w", err)
			}
			tr.Total = time.Since(start)
			return tr
		}
		reset()
		if string(ev.Data) == "[DONE]" {
			continue // some OpenAI-compatible providers append it; not a terminal marker
		}
		var e struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
			Response *struct {
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"response"`
		}
		if err := json.Unmarshal(ev.Data, &e); err != nil {
			continue // non-JSON events are activity, not signals
		}
		switch e.Type {
		case "response.completed", "response.incomplete":
			complete = true
		case "response.failed", "error":
			msg := "response failed"
			if e.Response != nil && e.Response.Error != nil && e.Response.Error.Message != "" {
				msg = e.Response.Error.Message
			} else if e.Message != "" {
				msg = e.Message
			} else if e.Error != nil && e.Error.Message != "" {
				msg = e.Error.Message
			}
			tr.Class = registry.SoakOther
			tr.Err = fmt.Errorf("%s", msg)
			tr.Total = time.Since(start)
			return tr
		}
	}
	if !complete {
		tr.Class = registry.SoakDropped
		tr.Err = fmt.Errorf("stream ended without response.completed or response.incomplete")
	} else {
		tr.Class = registry.SoakOK
	}
	tr.Total = time.Since(start)
	return tr
}

// soakHTTPClient returns an HTTP client whose transport holds idle
// connections open for hours, so a proxy-side idle timeout surfaces on reuse
// instead of being masked by the default 90s client-side reap.
func soakHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.IdleConnTimeout = 2 * time.Hour
	return &http.Client{Transport: tr}
}
