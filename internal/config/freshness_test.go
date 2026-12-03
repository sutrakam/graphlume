package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestFreshnessDefaultsOff: every freshness key is off until the user turns
// it on (README M18: each phase behind a key, off for one release).
func TestFreshnessDefaultsOff(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Freshness != (FreshnessUserConfig{}) {
		t.Errorf("freshness = %+v by default, want every key off", cfg.Freshness)
	}
}

// TestFreshnessIsUserConfigOnly: the block decides how this machine's
// processes share an index's write lock; a repository cannot set it.
func TestFreshnessIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "freshness:\n  async_refresh: true\n  writer_lease: true\n"+
		"  fair_lock: true\n  governor_slots: 3\n  background_bulk_rebuild: true\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	want := FreshnessUserConfig{AsyncRefresh: true, WriterLease: true, FairLock: true, GovernorSlots: 3, BackgroundBulkRebuild: true}
	if cfg.Freshness != want {
		t.Errorf("freshness = %+v, want %+v", cfg.Freshness, want)
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "freshness:\n  writer_lease: false\n")
	if _, err := Load(repo); err == nil || !strings.Contains(err.Error(), "freshness") {
		t.Fatalf(".graphlume.yml set freshness (err %v); a repository must not", err)
	}
}

func TestFreshnessGovernorSlotsAreBounded(t *testing.T) {
	for _, y := range []string{"freshness:\n  governor_slots: -1\n", "freshness:\n  governor_slots: 65\n"} {
		home := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", home)
		writeFile(t, filepath.Join(home, "config.yml"), y)
		if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "freshness.governor_slots") {
			t.Errorf("%q: err %v, want a freshness.governor_slots error", y, err)
		}
	}
}
