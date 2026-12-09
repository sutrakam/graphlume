package pipeline

import (
	"context"
	"fmt"
	"slices"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// RecordCapture stores walker's index.capture on the run, which a full index
// calls as it begins: the run's rows are all extracted under it.
func RecordCapture(ctx context.Context, reg *registry.Registry, runID int64, walker *fs.Walker) error {
	kept, all := walker.CaptureSet()
	return reg.SetRunCapture(ctx, runID, kept, all)
}

// captureChanged reports whether the run's rows were extracted under another
// index.capture than walker's.
func captureChanged(ctx context.Context, reg *registry.Registry, runID int64, walker *fs.Walker) (bool, error) {
	was, wasAll, err := reg.RunCapture(ctx, runID)
	if err != nil {
		return false, err
	}
	now, nowAll := walker.CaptureSet()
	if wasAll || nowAll {
		return wasAll != nowAll, nil
	}
	slices.Sort(was)
	return !slices.Equal(was, now), nil
}

// reconcileCapture makes an incremental pass whose index.capture differs from
// the one the run was extracted under extract every file again: otherwise
// only the edited files would follow the new setting, and the index would mix
// files with and without a family while nothing said so. The changes become a
// full comparison with the tree, every unchanged read file counted as
// modified. recorded is true when the setting differs, so the pass records
// it once every change is applied.
func reconcileCapture(ctx context.Context, reg *registry.Registry, runID int64, walker *fs.Walker, changes []FileChange) (_ []FileChange, recorded bool, err error) {
	changed, err := captureChanged(ctx, reg, runID, walker)
	if err != nil || !changed {
		return changes, false, err
	}
	all, err := diffAgainst(ctx, reg, runID, walker, "", "", 0)
	if err != nil {
		return nil, false, fmt.Errorf("index.capture changed: compare every file: %w", err)
	}
	for i := range all {
		if all[i].Kind == ChangeSame && all[i].SkipReason == "" {
			all[i].Kind = ChangeModified
			all[i].Touched = false
		}
	}
	return all, true, nil
}
