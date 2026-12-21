package httpx

import (
	"context"
	"net/http/httptrace"
	"sync"
	"time"
)

// ConnSnapshot is the connection-level outcome of one logical HTTP request.
// Attempts counts GotConn events; more than one means net/http retried on
// another connection (for example after a silently stale idle connection).
type ConnSnapshot struct {
	Attempts int   `json:"conn_attempts,omitempty"`
	Reused   int   `json:"conn_reused,omitempty"`
	New      int   `json:"conn_new,omitempty"`
	WasIdle  bool  `json:"conn_was_idle,omitempty"`
	IdleMS   int64 `json:"conn_idle_ms,omitempty"`
	Retried  bool  `json:"conn_retried,omitempty"`
}

// ConnTrace collects httptrace GotConn events for one HTTP request.
type ConnTrace struct {
	mu       sync.Mutex
	attempts int
	reused   int
	newConns int
	wasIdle  bool
	idle     time.Duration
}

// NewConnTrace creates an empty collector.
func NewConnTrace() *ConnTrace { return &ConnTrace{} }

func (c *ConnTrace) record(info httptrace.GotConnInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.attempts++
	if info.Reused {
		c.reused++
	} else {
		c.newConns++
	}
	if info.WasIdle {
		c.wasIdle = true
	}
	if info.IdleTime > c.idle {
		c.idle = info.IdleTime
	}
}

// Snapshot returns the current observations.
func (c *ConnTrace) Snapshot() ConnSnapshot {
	if c == nil {
		return ConnSnapshot{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return ConnSnapshot{
		Attempts: c.attempts,
		Reused:   c.reused,
		New:      c.newConns,
		WasIdle:  c.wasIdle,
		IdleMS:   c.idle.Milliseconds(),
		Retried:  c.attempts > 1,
	}
}

type connTraceKey struct{}

// WithConnTrace attaches a collector to ctx; HTTP clients attach an
// httptrace.ClientTrace when one is present.
func WithConnTrace(ctx context.Context, c *ConnTrace) context.Context {
	return context.WithValue(ctx, connTraceKey{}, c)
}

// ConnTraceFromContext returns the collector attached to ctx, or nil.
func ConnTraceFromContext(ctx context.Context) *ConnTrace {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(connTraceKey{}).(*ConnTrace)
	return c
}

// WithClientTrace returns ctx wrapped with an httptrace.ClientTrace feeding
// the attached ConnTrace. It returns ctx unchanged when no collector is set.
func WithClientTrace(ctx context.Context) context.Context {
	c := ConnTraceFromContext(ctx)
	if c == nil {
		return ctx
	}
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { c.record(info) },
	})
}
