package cli

import (
	"log/slog"
	"math"
	"os"
	"runtime/debug"

	"github.com/satyendrakumarsingh/graphlume/internal/governor"
)

// A process that only does background work (the auto-index a git hook
// starts, `watch`, a detached enrichment or embedding job) gives way to the
// user's own work: governor.LowerPriority. `serve` is never lowered, even with
// --watch: it answers an agent's edit check, which a person is waiting on.

// lowerPriority lowers this process for good; tests count the calls.
var lowerPriority = governor.LowerPriority

// machineBudget is the machine-wide admitted budget: `watch` takes its soft
// memory limit from it, and no memory limit, from a flag or from
// GRAPHLUME_MEMORY_LIMIT, may be larger. Tests set their own.
var machineBudget = governor.DefaultBudget

// backgroundWatch sets up a `watch` process: low priority, and a soft memory
// limit the size of the admitted budget.
func backgroundWatch(log *slog.Logger) {
	lowerPriority()
	applyBackgroundMemoryLimit(log)
}

// applyBackgroundMemoryLimit sets the soft memory limit of a long-running
// background process. GOMEMLIMIT, which the runtime has applied, is left
// alone; GRAPHLUME_MEMORY_LIMIT is used next ("off" sets none); otherwise the
// limit is the admitted budget, so the collector works harder before the
// watcher alone takes the share every GraphLume process on the machine is
// meant to stay within. A machine whose memory is unknown gets no limit.
func applyBackgroundMemoryLimit(log *slog.Logger) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	if spec := os.Getenv(memoryLimitEnv); spec != "" {
		n, err := parseMemoryLimit(spec)
		if err == nil {
			// Held to the machine budget as --memory-limit is; over it, the
			// watcher takes the budget below instead.
			err = checkLimitWithinBudget(n)
		}
		if err == nil {
			if n > 0 {
				debug.SetMemoryLimit(n)
			}
			return
		}
		log.Warn("ignoring "+memoryLimitEnv, "error", err)
	}
	b, err := machineBudget()
	if err != nil || b.Bytes == 0 {
		return
	}
	limit := int64(min(b.Bytes, math.MaxInt64))
	debug.SetMemoryLimit(limit)
	log.Debug("soft memory limit from the admitted budget", "bytes", limit)
}
