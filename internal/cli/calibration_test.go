package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestCalibratedTiersFollowTheKey(t *testing.T) {
	parallelTest(t)
	cfg := config.Defaults()
	if got := calibratedTiers(cfg); got != nil {
		t.Fatalf("off: %v", got)
	}
	cfg.CalibratedTiers = true
	if got := calibratedTiers(cfg); len(got) != len(calibration.Overrides()) {
		t.Fatalf("on: %d overrides, the table has %d", len(got), len(calibration.Overrides()))
	}
}
