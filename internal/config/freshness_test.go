package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestFreshnessDefaults: writer_lease and fair_lock are on unless the user
// config turns them off; async_refresh, which can answer before an edit is
// indexed, is off unless turned on.
func TestFreshnessDefaultsOn(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if f := cfg.Freshness; f.Async() || !f.Lease() || !f.Fair() {
		t.Errorf("freshness = %+v by default, want writer_lease and fair_lock on, async_refresh off", f)
	}
}

// TestFreshnessIsUserConfigOnly: the block decides how this machine's
// processes share an index's write lock; a repository cannot set it.
func TestFreshnessIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "freshness:\n  async_refresh: true\n  writer_lease: false\n"+
		"  fair_lock: false\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if f := cfg.Freshness; !f.Async() || f.Lease() || f.Fair() {
		t.Errorf("freshness = %+v, want async_refresh on and the others off, as the user config says", f)
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "freshness:\n  writer_lease: false\n")
	if _, err := Load(repo); err == nil || !strings.Contains(err.Error(), "freshness") {
		t.Fatalf(".graphlume.yml set freshness (err %v); a repository must not", err)
	}
}

// TestFreshnessMaxWatchDirs: the watcher's directory cap is read from the
// user config, unset stays zero (the watcher's own default), and a value out
// of range is refused instead of being quietly clamped.
func TestFreshnessMaxWatchDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "freshness:\n  max_watch_dirs: 20000\n")
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Freshness.MaxWatchDirs != 20000 {
		t.Errorf("max_watch_dirs = %d, want 20000", cfg.Freshness.MaxWatchDirs)
	}
	for _, bad := range []string{"-1", "1000001"} {
		writeFile(t, filepath.Join(home, "config.yml"), "freshness:\n  max_watch_dirs: "+bad+"\n")
		if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "max_watch_dirs") {
			t.Errorf("max_watch_dirs %s loaded (err %v), want it refused", bad, err)
		}
	}
}
