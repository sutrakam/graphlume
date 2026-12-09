package cli

import (
	"errors"
	"log/slog"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/governor"
)

// TestMemoryLimitFlagOnInitWatchResolve: every indexing command accepts
// --memory-limit and --workers, and rejects a bad value before doing work.
func TestMemoryLimitFlagOnInitWatchResolve(t *testing.T) {
	root := isolate(t)
	for _, name := range []string{"index", "init", "watch", "resolve"} {
		cmd, _, err := newRoot(&Global{}).Find([]string{name})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, flag := range []string{"memory-limit", "workers"} {
			if cmd.Flags().Lookup(flag) == nil {
				t.Errorf("%s has no --%s", name, flag)
			}
		}
		if _, err := run(t, root, name, "--memory-limit", "banana"); err == nil {
			t.Errorf("%s accepted --memory-limit banana", name)
		}
		if _, err := run(t, root, name, "--workers", "-2"); err == nil {
			t.Errorf("%s accepted --workers -2", name)
		}
	}
}

// TestExplicitLimitAboveBudgetRefused: a limit larger than the machine-wide
// budget is refused with the governor's over-budget error; "off" and a limit
// within the budget are not.
func TestExplicitLimitAboveBudgetRefused(t *testing.T) {
	prev := machineBudget
	machineBudget = func() (governor.Budget, error) { return governor.Budget{Dir: t.TempDir(), Bytes: 1 << 30}, nil }
	t.Cleanup(func() { machineBudget = prev })
	keepMemoryLimit(t)
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv(memoryLimitEnv, "")

	if err := validateMemoryFlags(0, "2GiB"); !errors.Is(err, governor.ErrOverBudget) {
		t.Errorf("2GiB over a 1GiB budget: err = %v, want ErrOverBudget", err)
	}
	for _, ok := range []string{"512MiB", "1GiB", "off"} {
		if err := validateMemoryFlags(0, ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	if _, err := newIndexMemoryLimit("2GiB", nil); !errors.Is(err, governor.ErrOverBudget) {
		t.Errorf("newIndexMemoryLimit: err = %v, want ErrOverBudget", err)
	}
}

// TestEnvLimitAboveBudgetRefused: GRAPHLUME_MEMORY_LIMIT is held to the
// machine budget as --memory-limit is: an index run refuses it, naming the
// variable, and a watcher warns and takes the budget instead.
func TestEnvLimitAboveBudgetRefused(t *testing.T) {
	prev := machineBudget
	machineBudget = func() (governor.Budget, error) { return governor.Budget{Dir: t.TempDir(), Bytes: 1 << 30}, nil }
	t.Cleanup(func() { machineBudget = prev })
	keepMemoryLimit(t)
	t.Setenv("GOMEMLIMIT", "")
	t.Setenv(memoryLimitEnv, "2GiB")

	m, err := newIndexMemoryLimit("", slog.New(slog.DiscardHandler))
	m.Restore()
	if !errors.Is(err, governor.ErrOverBudget) || !strings.Contains(err.Error(), memoryLimitEnv) {
		t.Errorf("env 2GiB over a 1GiB budget: err = %v, want ErrOverBudget naming %s", err, memoryLimitEnv)
	}
	applyBackgroundMemoryLimit(nil)
	if got := debug.SetMemoryLimit(-1); got != 1<<30 {
		t.Errorf("watcher limit = %d with env over the budget, want the budget %d", got, 1<<30)
	}
}
