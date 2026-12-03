package pipeline

import (
	"context"
	"fmt"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
)

var (
	calibrationMu sync.RWMutex
	calibration   []registry.TierOverride
)

// SetCalibration sets the per-(language, rule) tiers every later Resolve
// applies to the resolver's own edges. nil turns it off, which is the default
// (accuracy.calibrated_tiers: false). The CLI sets it once per process, from
// configuration, before any resolve: a full index, an incremental refresh and
// a watch-mode refresh all end in Resolve, so they all agree.
func SetCalibration(overrides []registry.TierOverride) {
	calibrationMu.Lock()
	defer calibrationMu.Unlock()
	calibration = append([]registry.TierOverride(nil), overrides...)
}

func currentCalibration() []registry.TierOverride {
	calibrationMu.RLock()
	defer calibrationMu.RUnlock()
	return calibration
}

// applyCalibration is the last step of Resolve.
func applyCalibration(ctx context.Context, reg *registry.Registry, runID int64) error {
	o := currentCalibration()
	if len(o) == 0 {
		return nil
	}
	if _, err := reg.ApplyCalibrationBy(ctx, runID, o, infer.ReasonKey); err != nil {
		return fmt.Errorf("apply calibrated tiers: %w", err)
	}
	return nil
}
