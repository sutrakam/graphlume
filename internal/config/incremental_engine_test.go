package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestIncrementalEngineSetting(t *testing.T) {
	load := func(t *testing.T, yaml string) (Config, error) {
		t.Helper()
		t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
		repo := t.TempDir()
		if yaml != "" {
			writeFile(t, filepath.Join(repo, RepoConfigName), yaml)
		}
		return Load(repo)
	}
	t.Run("default is v1", func(t *testing.T) {
		cfg, err := load(t, "")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.IncrementalEngine != "v1" {
			t.Errorf("IncrementalEngine = %q, want v1", cfg.IncrementalEngine)
		}
	})
	t.Run("v2 is taken", func(t *testing.T) {
		cfg, err := load(t, "index:\n  incremental_engine: v2\n")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.IncrementalEngine != "v2" {
			t.Errorf("IncrementalEngine = %q, want v2", cfg.IncrementalEngine)
		}
	})
	t.Run("anything else is refused", func(t *testing.T) {
		_, err := load(t, "index:\n  incremental_engine: v3\n")
		if err == nil || !strings.Contains(err.Error(), "index.incremental_engine") {
			t.Errorf("err = %v, want a refusal naming index.incremental_engine", err)
		}
	})
}
