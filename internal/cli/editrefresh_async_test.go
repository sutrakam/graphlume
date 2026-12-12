package cli

import (
	"context"
	"testing"
	"time"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// TestAsyncRefreshDoesNotBlockTheCall: a slow check does not hold the call.
func TestAsyncRefreshDoesNotBlockTheCall(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	r.async = true
	release := make(chan struct{})
	r.checkHook = func(context.Context) devmcp.RefreshOutcome {
		<-release
		return devmcp.RefreshOutcome{Refreshed: []string{"a.go"}}
	}
	start := time.Now()
	out := r.Refresh(context.Background())
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("call waited %v for the check", d)
	}
	if out.Pending == 0 {
		t.Errorf("outcome %+v, want Pending while the check runs", out)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if out = r.Refresh(context.Background()); len(out.Refreshed) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Each poll queues another check, which may land before the read: the
	// file can appear more than once, never zero times.
	if len(out.Refreshed) == 0 || out.Refreshed[0] != "a.go" {
		t.Errorf("finished check's files not handed out: %+v", out)
	}
	r.Close()
}

// TestAsyncRefreshWaitsBrieflyAfterOwnEdit: after Invalidate, a quick check
// is waited for, so the answer includes the agent's own edit.
func TestAsyncRefreshWaitsBrieflyAfterOwnEdit(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	r.async = true
	r.checkHook = func(context.Context) devmcp.RefreshOutcome {
		time.Sleep(50 * time.Millisecond)
		return devmcp.RefreshOutcome{Refreshed: []string{"edited.go"}}
	}
	r.Invalidate()
	out := r.Refresh(context.Background())
	if len(out.Refreshed) != 1 || out.Refreshed[0] != "edited.go" {
		t.Errorf("outcome %+v, want the edited file", out)
	}
	r.Close()
}
