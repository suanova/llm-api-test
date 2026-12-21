package runner

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"llm-api-test/internal/registry"
)

type ttlFakeProbe struct {
	mu      sync.Mutex
	calls   []registry.CacheProbe
	results []*registry.CacheProbeResult
	onCall  func(call int)
}

func (f *ttlFakeProbe) ID() string   { return "chat:cache-ttl" }
func (f *ttlFakeProbe) Desc() string { return "fake ttl probe" }
func (f *ttlFakeProbe) RunProbe(_ context.Context, _ string, probe registry.CacheProbe) *registry.CacheProbeResult {
	f.mu.Lock()
	f.calls = append(f.calls, probe)
	n := len(f.calls)
	var res *registry.CacheProbeResult
	if n-1 < len(f.results) {
		res = f.results[n-1]
	}
	fn := f.onCall
	f.mu.Unlock()
	if fn != nil {
		fn(n)
	}
	return res
}

func ttlResult(cached int, hit bool, err error) *registry.CacheProbeResult {
	return &registry.CacheProbeResult{
		InputTokens:   2000,
		Cached:        cached,
		CacheWrite:    1000,
		HitObserved:   hit,
		InputObserved: true,
		Content:       "CACHE_OK",
		TTFB:          time.Millisecond,
		TTFT:          time.Millisecond,
		Total:         time.Millisecond,
		Err:           err,
	}
}

func TestRunCacheTTLExpired(t *testing.T) {
	f := &ttlFakeProbe{results: []*registry.CacheProbeResult{
		ttlResult(0, true, nil),
		ttlResult(1000, true, nil),
		ttlResult(0, true, nil),
	}}
	rep := RunCacheTTL(context.Background(), f, "m", "chat", 0, 0, nil)
	if rep.Verdict != "cache expired" {
		t.Fatalf("Verdict = %q, want cache expired (reasons %v)", rep.Verdict, rep.Reasons)
	}
	if rep.Failed != 0 || len(rep.Reasons) != 0 {
		t.Errorf("Failed=%d Reasons=%v, want 0/none", rep.Failed, rep.Reasons)
	}
	if len(rep.Probes) != 3 || len(f.calls) != 3 {
		t.Fatalf("probes = %d calls = %d, want 3", len(rep.Probes), len(f.calls))
	}
	wantPhases := []string{"prewarm", "warm", "after"}
	for i, phase := range wantPhases {
		if rep.Probes[i].Phase != phase {
			t.Errorf("probe[%d].Phase = %q, want %q", i, rep.Probes[i].Phase, phase)
		}
		if f.calls[i].Prompt != f.calls[0].Prompt {
			t.Errorf("probe[%d] prompt differs from prewarm prompt", i)
		}
	}
}

func TestRunCacheTTLRetained(t *testing.T) {
	f := &ttlFakeProbe{results: []*registry.CacheProbeResult{
		ttlResult(0, true, nil),
		ttlResult(1000, true, nil),
		ttlResult(1000, true, nil),
	}}
	rep := RunCacheTTL(context.Background(), f, "m", "chat", 0, 0, nil)
	if rep.Verdict != "cache retained" {
		t.Fatalf("Verdict = %q, want cache retained (reasons %v)", rep.Verdict, rep.Reasons)
	}
}

func TestRunCacheTTLInconclusive(t *testing.T) {
	tests := []struct {
		name    string
		results []*registry.CacheProbeResult
		wantErr string
		failed  int
	}{
		{
			name: "warm miss",
			results: []*registry.CacheProbeResult{
				ttlResult(0, true, nil),
				ttlResult(0, true, nil),
				ttlResult(0, true, nil),
			},
			wantErr: "warm",
		},
		{
			name: "warm hit field missing",
			results: []*registry.CacheProbeResult{
				ttlResult(0, true, nil),
				ttlResult(1000, false, nil),
				ttlResult(0, true, nil),
			},
			wantErr: "cache-hit field",
		},
		{
			name: "after hit field missing",
			results: []*registry.CacheProbeResult{
				ttlResult(0, true, nil),
				ttlResult(1000, true, nil),
				ttlResult(0, false, nil),
			},
			wantErr: "cache-hit field",
		},
		{
			name: "after error",
			results: []*registry.CacheProbeResult{
				ttlResult(0, true, nil),
				ttlResult(1000, true, nil),
				ttlResult(0, true, errors.New("boom")),
			},
			wantErr: "after",
			failed:  1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &ttlFakeProbe{results: tc.results}
			rep := RunCacheTTL(context.Background(), f, "m", "chat", 0, 0, nil)
			if rep.Verdict != "inconclusive" {
				t.Fatalf("Verdict = %q, want inconclusive", rep.Verdict)
			}
			if tc.failed == 0 && rep.Failed != 0 {
				t.Errorf("Failed = %d, want 0", rep.Failed)
			}
			if tc.failed > 0 && rep.Failed != tc.failed {
				t.Errorf("Failed = %d, want %d", rep.Failed, tc.failed)
			}
			if len(rep.Reasons) == 0 || !strings.Contains(strings.Join(rep.Reasons, "; "), tc.wantErr) {
				t.Errorf("Reasons = %v, want mention %q", rep.Reasons, tc.wantErr)
			}
		})
	}
}

func TestRunCacheTTLContextCanceledDuringWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &ttlFakeProbe{
		results: []*registry.CacheProbeResult{
			ttlResult(0, true, nil),
			ttlResult(1000, true, nil),
			ttlResult(0, true, nil),
		},
		onCall: func(call int) {
			if call == 1 {
				cancel()
			}
		},
	}
	rep := RunCacheTTL(ctx, f, "m", "chat", 20*time.Millisecond, 20*time.Millisecond, nil)
	if rep.Verdict != "inconclusive" {
		t.Fatalf("Verdict = %q, want inconclusive", rep.Verdict)
	}
	if len(f.calls) != 1 {
		t.Errorf("probe calls = %d, want 1 after cancellation during warm wait", len(f.calls))
	}
	if len(rep.Reasons) == 0 || !strings.Contains(strings.Join(rep.Reasons, "; "), "did not complete") {
		t.Errorf("Reasons = %v, want did not complete", rep.Reasons)
	}
}
