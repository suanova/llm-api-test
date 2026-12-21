package messages

import (
	"context"

	"llm-api-test/internal/httpx"
	"llm-api-test/internal/registry"
)

// BenchmarkCase measures latency/throughput of single messages requests.
type BenchmarkCase struct {
	client          *Client
	maxTokens       int    // generation cap; 0 = default 4096
	reasoningEffort string // "none" maps to thinking {"type":"disabled"}
}

func (c *BenchmarkCase) ID() string   { return "messages:benchmark" }
func (c *BenchmarkCase) Desc() string { return "POST /v1/messages latency/throughput" }

func (c *BenchmarkCase) Run(ctx context.Context, model, prompt string) (out *registry.Metrics) {
	trace := httpx.NewConnTrace()
	ctx = httpx.WithConnTrace(ctx, trace)
	defer func() {
		if out != nil {
			out.Conn = trace.Snapshot()
		}
	}()
	maxTokens := c.maxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	// Bound generation: without a cap, a thorough prompt can run for
	// minutes, and output length is not what throughput measures.
	req := &Request{
		Model:     model,
		MaxTokens: maxTokens,
		Messages:  []Message{{Role: "user", Content: prompt}},
	}
	if c.reasoningEffort == "none" {
		req.Thinking = &Thinking{Type: "disabled"}
	}
	res, err := c.client.Send(ctx, req)
	if err != nil {
		if res == nil {
			return &registry.Metrics{Err: err}
		}
		m := res.Metrics
		m.Err = err
		return &m
	}
	m := res.Metrics
	m.Content = res.Content
	return &m
}
