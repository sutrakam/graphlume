package cli

import (
	stdctx "context"
	"errors"
	"runtime"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/governor"
	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

// The governor bounds how many BACKGROUND passes run at once on this machine,
// across every repository: auto-index, watch's refresh and bulk reindex, the
// serve leader's drain, the embeddings worker and the detached compiler
// enrichment. There is no setting: the bound is derived from the machine.
//
// LOCK ORDER (the rule that keeps this deadlock-free): a governor slot is
// always taken BEFORE reindex.lock, never while holding it, and a pass that
// holds a slot may then wait on reindex.lock. A holder of reindex.lock never
// waits for a slot, so no cycle exists. For the same reason the serve
// process's drain, which continues an agent's check that already holds
// reindex.lock, is not governed.
//
// Foreground work is never governed: the agent-priority edit check, tool
// calls, and every command a person types. A slot is a flock held by the
// process, so the OS frees it when the holder crashes or is killed.

// governorDir is where the slot files live; tests point it elsewhere.
var governorDir = governor.DefaultDir

// backgroundSlots is how many background passes may run at once: half the
// CPUs, never fewer than 2 (so one slow pass cannot starve the rest) nor more
// than 4 (past that the disk, not the CPU, is the limit).
func backgroundSlots() int {
	return min(max(runtime.NumCPU()/2, 2), 4)
}

// acquireBackgroundSlot takes a slot, waiting up to wait. When every slot
// stays taken it returns lockfile.ErrLocked, the "busy, try again later"
// answer every background caller already handles. A machine with no cache
// directory is not bounded: the returned slot is empty.
func acquireBackgroundSlot(ctx stdctx.Context, wait time.Duration) (*governor.Slot, error) {
	dir, err := governorDir()
	if err != nil {
		return nil, nil //nolint:nilerr // fail-open by design: no cache directory means no bound, documented above
	}
	slot, err := governor.Acquire(ctx, dir, backgroundSlots(), wait)
	if errors.Is(err, governor.ErrNoSlot) {
		return nil, lockfile.ErrLocked
	}
	return slot, err
}
