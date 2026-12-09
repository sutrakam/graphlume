package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestRefresher(t *testing.T) (*editRefresher, string) {
	t.Helper()
	root := isolate(t)
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatalf("configure: %v", err)
	}
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		t.Fatal(err)
	}
	return newEditRefresher(g, dbPath), root
}

// TestOpenFailureBacksOffAndRetries: a failed open is retried after a delay
// that doubles, up to a ceiling, and a success clears it.
func TestOpenFailureBacksOffAndRetries(t *testing.T) {
	parallelTest(t)
	r, _ := newTestRefresher(t)
	now := time.Unix(1_000_000, 0)
	r.now = func() time.Time { return now }
	fails := 2
	r.openHook = func() error {
		if fails > 0 {
			fails--
			return errors.New("index replaced")
		}
		return errStopAfterOpen
	}
	ctx := context.Background()
	if out := r.Refresh(ctx); out.Err == nil {
		t.Fatal("first open failure not reported")
	}
	now = now.Add(time.Second)
	r.dirty.Store(true)
	if out := r.Refresh(ctx); out.Err == nil || fails != 1 {
		t.Fatalf("retried inside the backoff (fails left %d, err %v)", fails, out.Err)
	}
	now = now.Add(openRetryFloor)
	r.dirty.Store(true)
	_ = r.Refresh(ctx)
	if fails != 0 {
		t.Fatalf("not retried after the backoff (fails left %d)", fails)
	}
	if r.openRetryAt.Sub(now) != 2*openRetryFloor {
		t.Errorf("second backoff %v, want %v", r.openRetryAt.Sub(now), 2*openRetryFloor)
	}
	now = now.Add(2 * openRetryFloor)
	r.dirty.Store(true)
	_ = r.Refresh(ctx)
	if r.openFailures != 0 {
		t.Errorf("failures %d after a good open, want 0", r.openFailures)
	}
}

// TestPendingSurvivesAFailedCheck: the trigger in reindex.pending is removed
// only after a check that succeeded, and only if no newer trigger arrived.
func TestPendingSurvivesAFailedCheck(t *testing.T) {
	parallelTest(t)
	r, root := newTestRefresher(t)
	pending := filepath.Join(root, ".graphlume", "reindex.pending")
	if err := os.WriteFile(pending, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.openHook = func() error { return errors.New("cannot open") }
	_ = r.Refresh(context.Background())
	if _, err := os.Stat(pending); err != nil {
		t.Fatalf("reindex.pending removed by a check that failed: %v", err)
	}
}
