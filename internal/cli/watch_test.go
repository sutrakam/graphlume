package cli

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// lockedBuffer is a bytes.Buffer a command can write while a test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// `graphlume watch` from start to stop: an edit that the index has not seen
// is reconciled before the banner, the banner says how many directories are
// watched, a later edit is picked up, and cancellation ends it promptly.
//
// The first of those is the one at risk. Start-up that reconciles and then
// registers its watches loses a file saved in between, which is in neither; the
// reconcile comes after the registration.
func TestWatchReconcilesThenWatchesThenStops(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	target := filepath.Join(root, "svc", "unrelated.go")
	appendTo := func(text string) {
		t.Helper()
		f, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // test fixture inside t.TempDir
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	appendTo("\nfunc SavedBeforeWatching() {}\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &lockedBuffer{}
	cmd := NewRoot()
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"--project", root, "watch", "--debounce", "20ms"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()

	waitFor := func(what string, within time.Duration) {
		t.Helper()
		deadline := time.Now().Add(within)
		for !strings.Contains(out.String(), what) {
			if time.Now().After(deadline) {
				t.Fatalf("no %q within %s; output so far:\n%s", what, within, out.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	waitFor("Watching ", 60*time.Second)
	banner := out.String()
	if !strings.Contains(banner, "directories") || !strings.Contains(banner, "ready in") {
		t.Errorf("the banner does not say how many directories are watched or how long start-up took:\n%s", banner)
	}
	// By the time the banner is printed the earlier edit is in the index.
	if got, err := run(t, root, "symbol", "SavedBeforeWatching"); err != nil || !strings.Contains(got, "SavedBeforeWatching") {
		t.Errorf("an edit made before watching began was not reconciled by the banner: %v\n%s", err, got)
	}

	// An edit while watching. In place, which is the kind macOS finds by
	// sweeping rather than from the kernel.
	// The update is logged, not printed, so the index is what is watched for
	// it.
	appendTo("\nfunc SavedWhileWatching() {}\n")
	deadline := time.Now().Add(60 * time.Second)
	for {
		got, err := run(t, root, "symbol", "SavedWhileWatching")
		if err == nil && strings.Contains(got, "SavedWhileWatching") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("an edit made while watching was not indexed within 60 s: %v\n%s", err, got)
		}
		time.Sleep(50 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("watch ended with an error on cancellation: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop within 30 s of cancellation")
	}
	if !strings.Contains(out.String(), "Stopped.") {
		t.Errorf("watch did not say it stopped:\n%s", out.String())
	}
}

// Cancelled before it has begun watching, `watch` says so and exits cleanly.
func TestWatchInterruptedDuringStartUp(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := &lockedBuffer{}
	cmd := NewRoot()
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"--project", root, "watch"})
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop within 30 s of a cancellation made before it started")
	}
	if strings.Contains(out.String(), "Watching ") {
		t.Errorf("a cancelled start printed the watching banner:\n%s", out.String())
	}
}

// A repository that sees no change for the idle period lets go of its writer
// connection and caches, and the next edit opens them again and is indexed.
func TestIdleRepoReleasesWriter(t *testing.T) {
	root := queryFixture(t)
	events := make(chan string, 8)
	var closedErr error
	var ignoreHeld, memFired atomic.Bool
	released := make(chan struct{}, 1)
	opts := watchOpts{
		idle:    1500 * time.Millisecond,
		onHold:  func(e string) { events <- e },
		memLine: func(_, _ uint64) { memFired.Store(true) },
		onReleased: func(closed *sql.DB, held bool) {
			closedErr = closed.Ping()
			ignoreHeld.Store(held)
			released <- struct{}{}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g, err := projectGlobal(&Global{cfg: config.Config{RepoRoot: t.TempDir()}}, root)
	if err != nil {
		t.Fatal(err)
	}
	g.Quiet = true
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() { done <- watchLoopOpts(ctx, g, 20*time.Millisecond, out, out, opts) }()

	wait := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("event %q, want %q", got, want)
			}
		case <-time.After(60 * time.Second):
			t.Fatalf("no %q event; output:\n%s", want, out.String())
		}
	}
	wait("released")
	<-released
	if closedErr == nil {
		t.Error("the writer connection still answers after release")
	}
	if ignoreHeld.Load() {
		t.Error("the ignore rules are still held after release")
	}
	if !memFired.Load() {
		t.Error("release did not report memory")
	}

	f, err := os.OpenFile(filepath.Join(root, "svc", "unrelated.go"), os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // fixture in t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\nfunc SavedAfterIdle() {}\n")
	_ = f.Close()
	wait("reopened")

	deadline := time.Now().Add(60 * time.Second)
	for {
		got, err := run(t, root, "symbol", "SavedAfterIdle")
		if err == nil && strings.Contains(got, "SavedAfterIdle") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("edit after the idle release was not indexed: %v\n%s", err, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop")
	}
}

// TestProjectGlobalKeepsWatchWorkers: watch --all builds each repository's
// Global with projectGlobal, so --workers has to reach every repository, not
// only the one the command started in.
func TestProjectGlobalKeepsWatchWorkers(t *testing.T) {
	root := t.TempDir()
	g, err := projectGlobal(&Global{cfg: config.Config{RepoRoot: t.TempDir()}, watchWorkers: 3}, root)
	if err != nil {
		t.Fatal(err)
	}
	if g.watchWorkers != 3 {
		t.Fatalf("watchWorkers = %d in another repository's Global, want 3", g.watchWorkers)
	}
}
