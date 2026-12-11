package cli

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/governor"
)

// countLowering replaces lowerPriority for the test and returns how many
// times it was called.
func countLowering(t *testing.T) *int {
	t.Helper()
	n := new(int)
	prev := lowerPriority
	lowerPriority = func() { *n++ }
	t.Cleanup(func() { lowerPriority = prev })
	return n
}

// keepMemoryLimit puts the process's soft memory limit back after the test.
func keepMemoryLimit(t *testing.T) {
	t.Helper()
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
}

// TestWatchAppliesMemoryLimit: `watch` is a background process, so it runs at
// low priority under a soft memory limit the size of the admitted budget.
func TestWatchAppliesMemoryLimit(t *testing.T) {
	root := isolate(t)
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv(memoryLimitEnv, "")
	keepMemoryLimit(t)
	lowered := countLowering(t)
	const budget = 3 << 30
	prevBudget := machineBudget
	machineBudget = func() (governor.Budget, error) { return governor.Budget{Dir: t.TempDir(), Bytes: budget}, nil }
	t.Cleanup(func() { machineBudget = prevBudget })

	// No index: the watcher stops at once, after the process is set up.
	if _, err := run(t, root, "watch"); err == nil {
		t.Fatal("watch without an index did not fail")
	}
	if got := debug.SetMemoryLimit(-1); got != budget {
		t.Errorf("memory limit = %d, want the admitted budget %d", got, budget)
	}
	if *lowered != 1 {
		t.Errorf("watch lowered its priority %d times, want 1", *lowered)
	}
}

// TestWatchMemoryLimitLeavesGOMEMLIMIT: a limit the runtime took from
// GOMEMLIMIT is the person's choice and stays.
func TestWatchMemoryLimitLeavesGOMEMLIMIT(t *testing.T) {
	keepMemoryLimit(t)
	t.Setenv("GOMEMLIMIT", "123456789")
	debug.SetMemoryLimit(123456789)
	prevBudget := machineBudget
	machineBudget = func() (governor.Budget, error) { return governor.Budget{Bytes: 1 << 30}, nil }
	t.Cleanup(func() { machineBudget = prevBudget })
	applyBackgroundMemoryLimit(nil)
	if got := debug.SetMemoryLimit(-1); got != 123456789 {
		t.Errorf("memory limit = %d, want GOMEMLIMIT's 123456789 kept", got)
	}
}

// TestServeNotLowered: `serve --watch` runs the same watcher inside the
// server, and the server answers an agent's edit check; neither may be
// lowered, nor put under the watcher's memory limit.
func TestServeNotLowered(t *testing.T) {
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	keepMemoryLimit(t)
	before := debug.SetMemoryLimit(-1)
	lowered := countLowering(t)

	emptyStdin(t)
	_, _ = run(t, root, "serve", "--watch")
	if *lowered != 0 {
		t.Errorf("serve lowered its priority %d times, want never", *lowered)
	}
	if got := debug.SetMemoryLimit(-1); got != before {
		t.Errorf("serve changed the memory limit to %d (was %d)", got, before)
	}
}

// emptyStdin gives the test an empty standard input, which ends an MCP
// session at once.
func emptyStdin(t *testing.T) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	empty, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	prevIn := os.Stdin
	os.Stdin = empty
	t.Cleanup(func() {
		os.Stdin = prevIn
		_ = empty.Close()
	})
}

// TestServeWatchStopsWithTheServer: the watcher `serve --watch` starts is
// stopped and waited for before serve returns. One left running kept the
// repository's watch lease and went on writing into .graphlume after the
// server had gone.
func TestServeWatchStopsWithTheServer(t *testing.T) {
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	emptyStdin(t)
	_, _ = run(t, root, "serve", "--watch")
	meta := filepath.Join(root, IndexDir)
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if watchedByOther(meta) {
			t.Fatal("the watcher serve --watch started still holds the watch lease after serve returned")
		}
	}
}
