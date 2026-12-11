package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// edgeDeadline bounds each command in these tests; past it the test dumps
// every goroutine and fails as a freeze.
const edgeDeadline = 90 * time.Second

func runWithin(t *testing.T, d time.Duration, root string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	type res struct {
		out string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		r := NewRoot()
		var out bytes.Buffer
		r.SetOut(&out)
		r.SetErr(&out)
		r.SetIn(strings.NewReader(""))
		r.SetArgs(append([]string{"--project", root, "--quiet"}, args...))
		err := r.ExecuteContext(ctx)
		ch <- res{out.String(), err}
	}()
	select {
	case r := <-ch:
		return r.out, r.err
	case <-time.After(d + 10*time.Second):
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		t.Fatalf("%v did not return within %s (context deadline ignored):\n%s", args, d, buf[:n])
		return "", nil
	}
}

// Readers never wait on the write lock: while another process holds
// reindex.lock (a long rebuild), every read command answers at once from the
// committed index, and a writer that cannot get the lock gives up within its
// bound and names the holder.
func TestEdgeReadersAnswerWhileTheWriteLockIsHeld(t *testing.T) {
	root, dbPath := builtProject(t)
	old := indexLockWait
	indexLockWait = 300 * time.Millisecond
	t.Cleanup(func() { indexLockWait = old })

	lock, err := fs.TryLock(filepath.Join(filepath.Dir(dbPath), "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Unlock() })

	for _, args := range [][]string{
		{"status"},
		{"symbol", "main"},
		{"search", "main"},
		{"scope", "fix the main function"},
		{"prompt", "--ground", "--mode", "always", "fix the main function"},
		{"handoff"},
		{"query", "SELECT count(*) FROM files WHERE index_run_id = :run"},
	} {
		start := time.Now()
		out, err := runWithin(t, 20*time.Second, root, args...)
		took := time.Since(start)
		if err != nil && strings.Contains(err.Error(), "another index is running") {
			t.Errorf("%v waited on the write lock: %v", args, err)
		}
		if took > 10*time.Second {
			t.Errorf("%v took %s with the write lock held elsewhere", args, took)
		}
		_ = out
	}
	for _, args := range [][]string{{"index"}, {"resolve"}, {"snapshot", "pack", "--allow-dirty"}} {
		start := time.Now()
		_, err := runWithin(t, 20*time.Second, root, args...)
		if err == nil || !strings.Contains(err.Error(), "another index is running") {
			t.Errorf("%v with the lock held: want 'another index is running', got %v", args, err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%v waited %s, past its %s lock bound", args, took, indexLockWait)
		}
	}
}

// A writer waiting for the lock stops as soon as its context is cancelled
// (Ctrl-C, a hook's deadline) instead of sitting out the whole wait.
func TestEdgeLockWaitHonoursCancellation(t *testing.T) {
	parallelTest(t)
	root, dbPath := builtProject(t)
	lock, err := fs.TryLock(filepath.Join(filepath.Dir(dbPath), "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Unlock() })
	start := time.Now()
	_, err = runWithin(t, 500*time.Millisecond, root, "index")
	if err == nil {
		t.Fatal("index succeeded with the lock held")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("index waited %s for a lock after its context ended (wait bound %s)", took, indexLockWait)
	}
}

// index, resolve, snapshot pack and readers all at once on one project, three
// rounds: every writer either finishes or waits its turn, nothing deadlocks,
// and the index passes the invariant gate afterwards.
func TestEdgeWriterReaderStormLeavesAValidIndex(t *testing.T) {
	parallelTest(t)
	root, _ := builtProject(t)
	// snapshot pack names the archive after a commit.
	gitRun(t, root, "init", "-q")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "init")
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures []string
	add := func(f string) { mu.Lock(); failures = append(failures, f); mu.Unlock() }
	for round := 0; round < 3; round++ {
		// A change for each round's writers to pick up.
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("edge_round_%d.go", round)),
			[]byte(fmt.Sprintf("package main\n\nfunc EdgeRound%d() int { return %d }\n", round, round)), 0o600); err != nil {
			t.Fatal(err)
		}
		for i, args := range [][]string{
			{"index"}, {"index"}, {"resolve"}, {"snapshot", "pack", "--allow-dirty", "--out", filepath.Join(t.TempDir(), "s.tar.gz")},
			{"status"}, {"symbol", "main"}, {"scope", "fix main"}, {"handoff"},
		} {
			wg.Add(1)
			go func(i int, args []string) {
				defer wg.Done()
				out, err := runWithin(t, edgeDeadline, root, args...)
				if err == nil || i >= 4 {
					return // readers may legitimately report a missing git
				}
				if !strings.Contains(err.Error(), "another index is running") {
					add(fmt.Sprintf("%v: %v\n%s", args, err, out))
				}
			}(i, args)
		}
		wg.Wait()
	}
	if len(failures) > 0 {
		t.Fatalf("writers failed for a reason other than waiting their turn:\n%s", strings.Join(failures, "\n"))
	}
	if out, err := runWithin(t, edgeDeadline, root, "index"); err != nil {
		t.Fatalf("final index: %v\n%s", err, out)
	}
	// The fixture's files over the size limit are a warning (they stay
	// searchable by a line scan, and doctor says so): degraded, and no
	// invariant check fails.
	if out, err := runWithin(t, edgeDeadline, root, "doctor", "--verify-index", "--strict"); doctorCode(t, err) != doctorDegraded {
		t.Fatalf("doctor --verify-index after the storm: %v, want exit %d\n%s", err, doctorDegraded, out)
	}
	out, err := runWithin(t, edgeDeadline, root, "symbol", "EdgeRound2")
	if err != nil || !strings.Contains(out, "EdgeRound2") {
		t.Fatalf("the last round's definition is not in the index: %v\n%s", err, out)
	}
}
