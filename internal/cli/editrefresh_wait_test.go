package cli

import (
	"context"
	"sync"
	"testing"
	"time"

	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

// TestToolCallDoesNotWaitOutASlowRefresh: with the default settings (no
// freshness.async_refresh) a tool call waits for the edit check only up to
// answerWait. A check that takes longer goes on by itself; the call answers
// from the index as committed and says a refresh is under way (Pending), and
// so does every call that arrives while it runs. The files it re-indexed are
// handed to the first call after it ends.
//
// Before, every call waited on the refresher's mutex for the whole check: 5 to
// 13 s behind a one-file Go edit on a repository of 800 Go files.
func TestToolCallDoesNotWaitOutASlowRefresh(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	r.async = false
	r.answerWait = 300 * time.Millisecond
	release := make(chan struct{})
	var mu sync.Mutex
	checks := 0
	r.checkHook = func(context.Context) devmcp.RefreshOutcome {
		mu.Lock()
		checks++
		first := checks == 1
		mu.Unlock()
		if first {
			<-release
			return devmcp.RefreshOutcome{LastCheck: time.Now(), Refreshed: []string{"a.go"}}
		}
		return devmcp.RefreshOutcome{LastCheck: time.Now()}
	}
	defer r.Close()

	for call := 1; call <= 3; call++ {
		start := time.Now()
		out := r.Refresh(context.Background())
		d := time.Since(start)
		if d > 5*time.Second {
			t.Fatalf("call %d waited %v behind a check that had not finished", call, d)
		}
		// The wait is one wait for the check, not one for each call.
		if call > 1 && d >= r.answerWait {
			t.Fatalf("call %d waited %v behind a check an earlier call had already waited out", call, d)
		}
		if out.Pending == 0 {
			t.Fatalf("call %d answered %+v while the check ran: want Pending, so the answer says it may be behind", call, out)
		}
		if len(out.Refreshed) != 0 {
			t.Fatalf("call %d was handed %v before the check that re-indexes it ended", call, out.Refreshed)
		}
	}

	close(release)
	deadline := time.Now().Add(10 * time.Second)
	var got devmcp.RefreshOutcome
	for time.Now().Before(deadline) {
		if got = r.Refresh(context.Background()); len(got.Refreshed) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(got.Refreshed) == 0 || got.Refreshed[0] != "a.go" {
		t.Fatalf("the finished check's files were not handed out: %+v", got)
	}
	// Nothing is running any more: a call is answered by its own check, with
	// no Pending left over.
	deadline = time.Now().Add(10 * time.Second)
	for {
		got = r.Refresh(context.Background())
		if got.Pending == 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got.Pending != 0 {
		t.Fatalf("once the check ended a call still answers Pending: %+v", got)
	}
}

// TestQuickRefreshIsWaitedFor: a check that ends inside answerWait is the
// call's own answer, with the files it re-indexed and no Pending.
func TestQuickRefreshIsWaitedFor(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	r.async = false
	r.answerWait = 30 * time.Second
	r.checkHook = func(context.Context) devmcp.RefreshOutcome {
		time.Sleep(20 * time.Millisecond)
		return devmcp.RefreshOutcome{LastCheck: time.Now(), Refreshed: []string{"edited.go"}}
	}
	defer r.Close()
	out := r.Refresh(context.Background())
	if out.Pending != 0 || len(out.Refreshed) != 1 || out.Refreshed[0] != "edited.go" {
		t.Fatalf("outcome %+v, want the edited file and no Pending", out)
	}
}
