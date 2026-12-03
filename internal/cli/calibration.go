package cli

import (
	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// calibratedTiers is the table every resolve in this process applies:
// nothing unless accuracy.calibrated_tiers is on.
func calibratedTiers(cfg config.Config) []registry.TierOverride {
	if !cfg.CalibratedTiers {
		return nil
	}
	var out []registry.TierOverride
	for _, o := range calibration.Overrides() {
		out = append(out, registry.TierOverride(o))
	}
	return out
}
