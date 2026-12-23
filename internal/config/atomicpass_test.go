package config

import (
	"path/filepath"
	"testing"
)

// TestAtomicPassLimitsAreCapped: a checked-in config cannot make an atomic
// pass hold the writer past MaxAtomicPassFiles files or MaxAtomicPassBudget.
func TestAtomicPassLimitsAreCapped(t *testing.T) {
	load := func(t *testing.T, yaml string) (Config, error) {
		t.Helper()
		t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
		repo := t.TempDir()
		writeFile(t, filepath.Join(repo, RepoConfigName), yaml)
		return Load(repo)
	}
	cfg, err := load(t, "index:\n  atomic_pass_files: 1000000\n  atomic_pass_budget: 100000s\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AtomicPassFiles != MaxAtomicPassFiles {
		t.Errorf("AtomicPassFiles = %d, want the cap %d", cfg.AtomicPassFiles, MaxAtomicPassFiles)
	}
	if got := cfg.AtomicPassBudgetDuration(); got != MaxAtomicPassBudget {
		t.Errorf("AtomicPassBudgetDuration = %s, want the cap %s", got, MaxAtomicPassBudget)
	}
	cfg, err = load(t, "index:\n  atomic_pass_files: 50\n  atomic_pass_budget: 3s\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AtomicPassFiles != 50 || cfg.AtomicPassBudgetDuration().String() != "3s" {
		t.Errorf("values under the cap changed: files %d, budget %s", cfg.AtomicPassFiles, cfg.AtomicPassBudgetDuration())
	}
}
