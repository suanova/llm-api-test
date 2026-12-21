package guard

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func TestLimitsValidate(t *testing.T) {
	valid := []Limits{
		{},
		{MaxRequests: 10, TimeoutSeconds: 90, MaxOutputTokens: 4096, MaxInputBytes: 100000},
		{MaxEstimatedCost: 60, MaxOutputTokens: 4096, InputCostPerMillion: 8, OutputCostPerMillion: 28},
	}
	for _, l := range valid {
		if err := l.Validate(); err != nil {
			t.Errorf("%+v: unexpected error %v", l, err)
		}
	}
	invalid := []Limits{
		{MaxRequests: -1},
		{TimeoutSeconds: -1},
		{TimeoutSeconds: 601},
		{MaxOutputTokens: -1},
		{MaxInputBytes: -1},
		{MaxEstimatedCost: -1},
		{InputCostPerMillion: -1},
		{OutputCostPerMillion: -1},
		{MaxEstimatedCost: 60, MaxOutputTokens: 4096, InputCostPerMillion: 8},
		{MaxEstimatedCost: 60, InputCostPerMillion: 8, OutputCostPerMillion: 28},
		{MaxEstimatedCost: 60, MaxOutputTokens: 4096, OutputCostPerMillion: 28},
	}
	for _, l := range invalid {
		if err := l.Validate(); err == nil {
			t.Errorf("%+v: expected validation error", l)
		}
	}
}

func TestBeginNoGuard(t *testing.T) {
	ctx, release, err := Begin(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatalf("Begin error = %v", err)
	}
	if release != nil {
		t.Error("release != nil without a guard")
	}
	if ctx == nil {
		t.Error("ctx = nil")
	}
}

func TestBeginRequestLimit(t *testing.T) {
	g := New(Limits{MaxRequests: 2})
	ctx := WithContext(context.Background(), g)
	for i := 0; i < 2; i++ {
		if _, _, err := Begin(ctx, []byte(`{"max_tokens":16}`)); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	_, _, err := Begin(ctx, []byte(`{"max_tokens":16}`))
	if err == nil || !strings.Contains(err.Error(), "request limit") {
		t.Fatalf("third request error = %v, want request limit", err)
	}
	if reqs, _ := g.Usage(); reqs != 2 {
		t.Errorf("requests = %d, want 2", reqs)
	}
}

func TestBeginOutputCap(t *testing.T) {
	g := New(Limits{MaxOutputTokens: 100})
	ctx := WithContext(context.Background(), g)
	for _, body := range []string{
		`{"max_tokens":100}`,
		`{"max_completion_tokens":100}`,
		`{"max_output_tokens":100}`,
		`{"model":"m"}`,
		`not-json`,
	} {
		if _, _, err := Begin(ctx, []byte(body)); err != nil {
			t.Errorf("body %s: unexpected error %v", body, err)
		}
	}
	for _, body := range []string{
		`{"max_tokens":101}`,
		`{"max_completion_tokens":101}`,
		`{"max_output_tokens":101}`,
	} {
		_, _, err := Begin(ctx, []byte(body))
		if err == nil || !strings.Contains(err.Error(), "output cap") {
			t.Errorf("body %s: error = %v, want output cap", body, err)
		}
	}
	if reqs, _ := g.Usage(); reqs != 5 {
		t.Errorf("requests = %d, want 5 (rejected requests not counted)", reqs)
	}
}

func TestBeginInputBytes(t *testing.T) {
	g := New(Limits{MaxInputBytes: 8})
	ctx := WithContext(context.Background(), g)
	if _, _, err := Begin(ctx, []byte(`{"a":1}`)); err != nil {
		t.Fatalf("small body error = %v", err)
	}
	_, _, err := Begin(ctx, []byte(`{"a":123456}`))
	if err == nil || !strings.Contains(err.Error(), "input body") {
		t.Fatalf("large body error = %v, want input body", err)
	}
}

func TestBeginEstimatedCost(t *testing.T) {
	// 100 input bytes * 10/M + 100 output tokens * 100/M = 0.011 per request.
	l := Limits{
		MaxOutputTokens:      100,
		MaxEstimatedCost:     0.02,
		InputCostPerMillion:  10,
		OutputCostPerMillion: 100,
	}
	if err := l.Validate(); err != nil {
		t.Fatal(err)
	}
	g := New(l)
	ctx := WithContext(context.Background(), g)
	body := []byte(strings.Repeat("x", 100))
	if _, _, err := Begin(ctx, body); err != nil {
		t.Fatalf("first request error = %v", err)
	}
	_, _, err := Begin(ctx, body)
	if err == nil || !strings.Contains(err.Error(), "estimated cost limit") {
		t.Fatalf("second request error = %v, want estimated cost limit", err)
	}
	reqs, cost := g.Usage()
	if reqs != 1 || cost < 0.0109 || cost > 0.0111 {
		t.Errorf("usage = (%d, %f), want (1, 0.011)", reqs, cost)
	}
}

func TestBeginTimeout(t *testing.T) {
	g := New(Limits{TimeoutSeconds: 1})
	ctx := WithContext(context.Background(), g)
	gctx, release, err := Begin(ctx, []byte(`{}`))
	if err != nil {
		t.Fatalf("Begin error = %v", err)
	}
	if release == nil {
		t.Fatal("release = nil, want timeout cancel")
	}
	deadline, ok := gctx.Deadline()
	if !ok {
		t.Fatal("guarded context has no deadline")
	}
	if d := time.Until(deadline); d <= 0 || d > time.Second {
		t.Errorf("deadline in %s, want within 1s", d)
	}
	release()
	if gctx.Err() == nil {
		t.Error("release did not cancel the timeout context")
	}
}

type closeTracker struct {
	closed bool
}

func (c *closeTracker) Read([]byte) (int, error) { return 0, io.EOF }
func (c *closeTracker) Close() error             { c.closed = true; return nil }

func TestWrapBodyReleasesOnClose(t *testing.T) {
	body := &closeTracker{}
	released := 0
	wrapped := WrapBody(body, func() { released++ })
	if err := wrapped.Close(); err != nil {
		t.Fatal(err)
	}
	if !body.closed || released != 1 {
		t.Errorf("closed=%v released=%d, want true/1", body.closed, released)
	}
	if WrapBody(body, nil) != body {
		t.Error("WrapBody with nil release should return the original body")
	}
}
