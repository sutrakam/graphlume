package config

import (
	"path/filepath"
	"testing"
)

// TestDataDumpsAreLeftOutUnlessTheRepoAsks: data dumps (SQL that is only
// rows, data files over the size limit) are not indexed by default; a
// repository that wants them sets index.include_data_dumps.
func TestDataDumpsAreLeftOutUnlessTheRepoAsks(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IncludeDataDumps {
		t.Error("IncludeDataDumps is on by default")
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "index:\n  include_data_dumps: true\n")
	cfg, err = Load(repo)
	if err != nil {
		t.Fatalf("include_data_dumps was refused: %v", err)
	}
	if !cfg.IncludeDataDumps {
		t.Error("index.include_data_dumps: true was not taken")
	}
}

// index.submodules admits submodule checkouts to the walk; off by default.
func TestSubmodulesKeyIsOffByDefault(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Submodules {
		t.Error("Submodules is on by default")
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "index:\n  submodules: true\n")
	cfg, err = Load(repo)
	if err != nil {
		t.Fatalf("submodules was refused: %v", err)
	}
	if !cfg.Submodules {
		t.Error("index.submodules: true was not taken")
	}
}
