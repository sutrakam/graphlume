package pipeline

import (
	"context"
	"errors"
	"fmt"

	"github.com/sutrakam/graphlume/internal/registry"
)

// ErrSilentShrink is returned by an incremental pass that would have left the
// files it did not change with fewer definitions than they had (audit 2).
//
// An incremental pass replaces only the files it was given; nothing it does
// may remove a definition from any other file. If that happens anyway (a
// cascade that reaches too far, a fault in a replace) the pass fails loudly
// instead of publishing the loss: inside an atomic pass (AtomicPass) the
// whole write transaction is rolled back and readers keep the revision they
// had; a sliced pass stops before the run is stamped as updated, and the
// error names the files' loss. Edges are not counted here: an unchanged
// file's edges can rightly go (its target was deleted, a new candidate made
// the call ambiguous, the compiler withdrew a guess), and the differential
// harness (audit_differential_test.go) compares them with a full index.
var ErrSilentShrink = errors.New("an incremental pass removed definitions from files it did not change")

// shrinkGuard holds what the files outside a pass's change set defined before
// the pass.
type shrinkGuard struct {
	paths     []string
	unchanged int
}

// changedPaths is every path a pass writes or deletes.
func changedPaths(changes []FileChange) []string {
	out := make([]string, 0, len(changes))
	for _, ch := range changes {
		if ch.Kind != ChangeSame {
			out = append(out, ch.Path)
		}
	}
	return out
}

// newShrinkGuard counts, before any file is replaced, what the files outside
// changes define.
func newShrinkGuard(ctx context.Context, reg *registry.Registry, runID int64, changes []FileChange) (*shrinkGuard, error) {
	paths := changedPaths(changes)
	total, in, err := reg.DefinitionTotals(ctx, runID, paths)
	if err != nil {
		return nil, err
	}
	return &shrinkGuard{paths: paths, unchanged: total - in}, nil
}

// check counts again once the pass has finished, and fails when the files
// outside the change set lost a definition.
func (g *shrinkGuard) check(ctx context.Context, reg *registry.Registry, runID int64) error {
	if g == nil {
		return nil
	}
	total, in, err := reg.DefinitionTotals(ctx, runID, g.paths)
	if err != nil {
		return err
	}
	if now := total - in; now < g.unchanged {
		return fmt.Errorf("%w: they defined %d, now %d; nothing was published from this pass",
			ErrSilentShrink, g.unchanged, now)
	}
	return nil
}

// afterApplyForTest, when set, runs once a pass has replaced its files and
// before it resolves: a test removes a definition of an unchanged file there.
var afterApplyForTest func(ctx context.Context, reg *registry.Registry, runID int64)
