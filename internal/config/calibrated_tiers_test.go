package config

import (
	"path/filepath"
	"testing"
)

func TestCalibratedTiersIsOffUnlessTheUserTurnsItOn(t *testing.T) {
	if Defaults().CalibratedTiers {
		t.Fatal("calibrated tiers must default to off for one release")
	}
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
	writeFile(t, filepath.Join(cfgHome, "config.yml"), "accuracy:\n  calibrated_tiers: true\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.CalibratedTiers {
		t.Fatal("accuracy.calibrated_tiers: true in user config did not turn it on")
	}
}

func TestARepositoryCannotTurnOnCalibratedTiers(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), "accuracy:\n  calibrated_tiers: true\n")
	cfg, err := Load(repo)
	if err == nil && cfg.CalibratedTiers {
		t.Fatal("a repository turned on calibrated tiers")
	}
}
