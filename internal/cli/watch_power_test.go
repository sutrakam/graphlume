package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/power"
)

// On battery below 20% a watcher holds an edit back and says why; once the
// machine recovers, the edit is indexed.
func TestWatchDefersRefreshOnLowBattery(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	var low atomic.Bool
	low.Store(true)
	opts := watchOpts{power: power.SourceFunc(func() power.Status {
		if low.Load() {
			return power.Status{OnBattery: true, Percent: 12}
		}
		return power.Status{Percent: 90}
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g, err := projectGlobal(&Global{cfg: config.Config{RepoRoot: t.TempDir()}}, root)
	if err != nil {
		t.Fatal(err)
	}
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() { done <- watchLoopOpts(ctx, g, 20*time.Millisecond, out, out, opts) }()

	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for !ok() {
			select {
			case err := <-done:
				t.Fatalf("watch stopped while waiting for %s: %v\n%s", what, err, out.String())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %s; output:\n%s", what, out.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitFor("ready", func() bool { return strings.Contains(out.String(), "Watching") })

	f, err := os.OpenFile(filepath.Join(root, "svc", "unrelated.go"), os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // fixture in t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprint(f, "\nfunc OnBatteryEdit() {}\n")
	_ = f.Close()

	waitFor("deferral message", func() bool { return strings.Contains(out.String(), "refresh deferred: on battery at 12%") })
	time.Sleep(1500 * time.Millisecond)
	if got, err := run(t, root, "symbol", "OnBatteryEdit"); err == nil && strings.Contains(got, "svc/unrelated.go") {
		t.Errorf("edit indexed while deferred:\n%s", got)
	}
	if n := strings.Count(out.String(), "refresh deferred"); n != 1 {
		t.Errorf("deferral reported %d times, want once:\n%s", n, out.String())
	}

	low.Store(false)
	waitFor("the edit indexed after recovery", func() bool {
		got, err := run(t, root, "symbol", "OnBatteryEdit")
		return err == nil && strings.Contains(got, "OnBatteryEdit")
	})
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop")
	}
}
