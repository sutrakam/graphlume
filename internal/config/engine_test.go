package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestEngineKeysAreReadFromTheRepositoryConfig(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), "engine:\n  edge_correctness: true\n  gotypes_scope: affected\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EdgeCorrectness || cfg.GoTypesScope != GoTypesScopeAffected {
		t.Fatalf("EdgeCorrectness=%v GoTypesScope=%q, want true and affected", cfg.EdgeCorrectness, cfg.GoTypesScope)
	}
}

// TestEngineDefaults: edge correctness stays off; the Go type check after an
// edit is scoped to the packages the edit can change, since a scoped check
// ends in the edges a full one holds (pipeline.TestAffectedScopeEqualsFull).
func TestEngineDefaults(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EdgeCorrectness || cfg.GoTypesScope != GoTypesScopeAffected {
		t.Fatalf("defaults EdgeCorrectness=%v GoTypesScope=%q, want false and affected", cfg.EdgeCorrectness, cfg.GoTypesScope)
	}
}

func TestEngineRejectsAnUnknownScope(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), "engine:\n  gotypes_scope: some\n")
	_, err := Load(repo)
	if err == nil || !strings.Contains(err.Error(), "engine.gotypes_scope") {
		t.Fatalf("err = %v, want one naming engine.gotypes_scope", err)
	}
}
