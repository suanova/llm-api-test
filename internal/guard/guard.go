// Package guard enforces per-run budget and safety limits on live API
// requests: total request count, per-request timeout, output-token cap, input
// body size, and a conservative estimated-cost budget.
package guard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

// Limits configures the per-run request guardrails. A zero value disables
// every limit. Cost fields are expressed in the provider's billing currency
// per million tokens.
type Limits struct {
	MaxRequests          int     `yaml:"max_requests"`
	TimeoutSeconds       int     `yaml:"timeout_seconds"`
	MaxOutputTokens      int     `yaml:"max_output_tokens"`
	MaxInputBytes        int     `yaml:"max_input_bytes"`
	MaxEstimatedCost     float64 `yaml:"max_estimated_cost"`
	InputCostPerMillion  float64 `yaml:"input_cost_per_million"`
	OutputCostPerMillion float64 `yaml:"output_cost_per_million"`
}

// Validate rejects negative limits and an incomplete cost configuration.
func (l Limits) Validate() error {
	switch {
	case l.MaxRequests < 0:
		return fmt.Errorf("limits.max_requests must be >= 0")
	case l.TimeoutSeconds < 0 || l.TimeoutSeconds > 600:
		return fmt.Errorf("limits.timeout_seconds must be 0 or 1..600")
	case l.MaxOutputTokens < 0:
		return fmt.Errorf("limits.max_output_tokens must be >= 0")
	case l.MaxInputBytes < 0:
		return fmt.Errorf("limits.max_input_bytes must be >= 0")
	case l.MaxEstimatedCost < 0:
		return fmt.Errorf("limits.max_estimated_cost must be >= 0")
	case l.InputCostPerMillion < 0:
		return fmt.Errorf("limits.input_cost_per_million must be >= 0")
	case l.OutputCostPerMillion < 0:
		return fmt.Errorf("limits.output_cost_per_million must be >= 0")
	}
	if l.MaxEstimatedCost > 0 && (l.MaxOutputTokens <= 0 || l.InputCostPerMillion <= 0 || l.OutputCostPerMillion <= 0) {
		return fmt.Errorf("limits.max_estimated_cost requires max_output_tokens, input_cost_per_million and output_cost_per_million")
	}
	return nil
}

// Guard tracks one run's request count and estimated cost.
type Guard struct {
	limits        Limits
	mu            sync.Mutex
	requests      int
	estimatedCost float64
}

// New builds a Guard for the given limits.
func New(l Limits) *Guard { return &Guard{limits: l} }

// Usage reports how many requests were admitted and the cumulative estimated
// cost reserved for them.
func (g *Guard) Usage() (requests int, estimatedCost float64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.requests, g.estimatedCost
}

type ctxKey struct{}

// WithContext attaches g to ctx. HTTP clients read it via Begin.
func WithContext(ctx context.Context, g *Guard) context.Context {
	return context.WithValue(ctx, ctxKey{}, g)
}

// FromContext returns the Guard attached to ctx, or nil.
func FromContext(ctx context.Context) *Guard {
	if ctx == nil {
		return nil
	}
	g, _ := ctx.Value(ctxKey{}).(*Guard)
	return g
}

// Begin checks the limits for one request body and admits it, returning a
// context with the per-request timeout applied and a release function that
// must be called when the response body is closed (or the request fails).
// When no guard is attached or all limits are zero, Begin is a no-op.
func Begin(ctx context.Context, body []byte) (context.Context, func(), error) {
	g := FromContext(ctx)
	if g == nil || g.limits == (Limits{}) {
		return ctx, nil, nil
	}
	l := g.limits
	if l.MaxInputBytes > 0 && len(body) > l.MaxInputBytes {
		return nil, nil, fmt.Errorf("guard: input body %d bytes exceeds limit %d", len(body), l.MaxInputBytes)
	}
	var explicitOutput int
	if l.MaxOutputTokens > 0 || l.MaxEstimatedCost > 0 {
		explicitOutput = requestOutputCap(body)
	}
	if l.MaxOutputTokens > 0 && explicitOutput > l.MaxOutputTokens {
		return nil, nil, fmt.Errorf("guard: request output cap %d exceeds limit %d", explicitOutput, l.MaxOutputTokens)
	}
	var reserve float64
	if l.MaxEstimatedCost > 0 {
		outTokens := explicitOutput
		if outTokens <= 0 {
			outTokens = l.MaxOutputTokens
		}
		reserve = (float64(len(body))*l.InputCostPerMillion + float64(outTokens)*l.OutputCostPerMillion) / 1e6
	}
	g.mu.Lock()
	if l.MaxRequests > 0 && g.requests >= l.MaxRequests {
		g.mu.Unlock()
		return nil, nil, fmt.Errorf("guard: request limit reached (%d)", l.MaxRequests)
	}
	if l.MaxEstimatedCost > 0 && g.estimatedCost+reserve > l.MaxEstimatedCost+1e-9 {
		spent := g.estimatedCost
		g.mu.Unlock()
		return nil, nil, fmt.Errorf("guard: estimated cost limit reached (%.4f + %.4f > %.4f)", spent, reserve, l.MaxEstimatedCost)
	}
	g.requests++
	g.estimatedCost += reserve
	g.mu.Unlock()
	if l.TimeoutSeconds > 0 {
		tctx, cancel := context.WithTimeout(ctx, time.Duration(l.TimeoutSeconds)*time.Second)
		return tctx, cancel, nil
	}
	return ctx, nil, nil
}

// requestOutputCap returns the largest positive generation cap explicitly set
// on the request body (max_tokens, max_completion_tokens or
// max_output_tokens). It returns 0 when the request omits a cap or the body is
// not a JSON object.
func requestOutputCap(body []byte) int {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return 0
	}
	out := 0
	for _, key := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		v, ok := raw[key]
		if !ok {
			continue
		}
		var n int
		if err := json.Unmarshal(v, &n); err == nil && n > out {
			out = n
		}
	}
	return out
}

type releaseBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *releaseBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}

// WrapBody invokes release when the response body is closed. A nil release
// returns body unchanged.
func WrapBody(body io.ReadCloser, release func()) io.ReadCloser {
	if body == nil || release == nil {
		return body
	}
	return &releaseBody{ReadCloser: body, release: release}
}
