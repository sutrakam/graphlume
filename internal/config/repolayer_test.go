package config

import (
	"path/filepath"
	"slices"
	"testing"
)

// loadLayers writes a user config (when user is not empty) and a repository
// config, and loads the result.
func loadLayers(t *testing.T, user, repo string) Config {
	t.Helper()
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	if user != "" {
		writeFile(t, filepath.Join(home, "config.yml"), user)
	}
	writeFile(t, filepath.Join(root, RepoConfigName), repo)
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestRepoConfigCannotRaiseBudgets(t *testing.T) {
	cfg := loadLayers(t, "context:\n  max_files: 30\n", "context:\n  max_files: 100000\nmcp:\n  profile: full\n")
	if cfg.MaxFiles != 30 {
		t.Fatalf("max_files = %d, want 30", cfg.MaxFiles)
	}
	if cfg.MCPProfile == MCPFull {
		t.Fatal("repo layer must not select the full profile")
	}
	if len(cfg.Warnings) == 0 {
		t.Fatal("clamping must be reported")
	}
}

func TestRepoConfigCanLowerBudgets(t *testing.T) {
	cfg := loadLayers(t, "context:\n  max_files: 100\n", "context:\n  max_files: 10\n")
	if cfg.MaxFiles != 10 {
		t.Fatalf("max_files = %d, want 10", cfg.MaxFiles)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("lowering a budget is not clamping, got warnings %q", cfg.Warnings)
	}
}

func TestRepoCeilingAppliesWithoutUserValue(t *testing.T) {
	cfg := loadLayers(t, "", "context:\n  max_files: 100000\n")
	if cfg.MaxFiles != 200 {
		t.Fatalf("max_files = %d, want the ceiling 200", cfg.MaxFiles)
	}
	if len(cfg.Warnings) != 1 {
		t.Fatalf("want one warning, got %q", cfg.Warnings)
	}
}

// A user's own budget above the repository ceiling is the user's choice and
// is kept when the repository says nothing.
func TestRepoConfigUserBudgetAboveCeilingIsKept(t *testing.T) {
	cfg := loadLayers(t, "context:\n  max_symbols: 5000\n", "project:\n  name: x\n")
	if cfg.MaxSymbols != 5000 {
		t.Fatalf("max_symbols = %d, want the user's 5000", cfg.MaxSymbols)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("the user's own setting must not be refused, got %q", cfg.Warnings)
	}
}

func TestRepoConfigUserSettingsWin(t *testing.T) {
	cfg := loadLayers(t,
		"mcp:\n  profile: standard\ncapabilities: [code]\nengine:\n  gotypes_scope: full\nindex:\n  incremental_engine: v1\n",
		"mcp:\n  profile: compact\ncapabilities: [code, sql]\nengine:\n  gotypes_scope: affected\nindex:\n  incremental_engine: v2\n")
	if cfg.MCPProfile != MCPStandard {
		t.Errorf("profile = %q, want the user's standard", cfg.MCPProfile)
	}
	if !slices.Equal(cfg.Capabilities, []string{"code"}) {
		t.Errorf("capabilities = %q, want the user's [code]", cfg.Capabilities)
	}
	if cfg.GoTypesScope != GoTypesScopeFull {
		t.Errorf("gotypes_scope = %q, want the user's full", cfg.GoTypesScope)
	}
	if cfg.IncrementalEngine != "v1" {
		t.Errorf("incremental_engine = %q, want the user's v1", cfg.IncrementalEngine)
	}
	if len(cfg.Warnings) != 4 {
		t.Errorf("want one warning per overridden key, got %q", cfg.Warnings)
	}
}

func TestRepoConfigChoosesWhenUserSilent(t *testing.T) {
	cfg := loadLayers(t, "", "mcp:\n  profile: standard\nengine:\n  gotypes_scope: affected\nindex:\n  incremental_engine: v2\n")
	if cfg.MCPProfile != MCPStandard || cfg.GoTypesScope != GoTypesScopeAffected || cfg.IncrementalEngine != "v2" {
		t.Fatalf("repo values not applied: profile %q, scope %q, engine %q", cfg.MCPProfile, cfg.GoTypesScope, cfg.IncrementalEngine)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("got warnings %q", cfg.Warnings)
	}
}

func TestRepoConfigFullProfileAllowedFromUser(t *testing.T) {
	cfg := loadLayers(t, "mcp:\n  profile: full\n", "mcp:\n  profile: full\n")
	if cfg.MCPProfile != MCPFull {
		t.Fatalf("profile = %q, want the user's full", cfg.MCPProfile)
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("got warnings %q", cfg.Warnings)
	}
}
