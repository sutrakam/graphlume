package config

import (
	"path/filepath"
	"testing"
)

// mcp.structured_content is off by default and either config file turns it
// on; the profiles that answer in text alone are compact (and its alias) and
// minimal, the default.
func TestStructuredContentKey(t *testing.T) {
	if Defaults().MCPStructuredContent {
		t.Fatal("mcp.structured_content must default to false")
	}
	for p, want := range map[MCPProfile]bool{
		"": true, MCPMinimal: true, MCPCompact: true, MCPFrontdoor: true, MCPStandard: false, MCPFull: false,
	} {
		if p.TextOnly() != want {
			t.Errorf("%q.TextOnly() = %v, want %v", p, !want, want)
		}
	}
	if !DefaultProfile.TextOnly() {
		t.Error("the default profile must be a text-only one")
	}

	t.Run("repository", func(t *testing.T) {
		repo := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
		writeFile(t, filepath.Join(repo, RepoConfigName), "mcp:\n  structured_content: true\n")
		cfg, err := Load(repo)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.MCPStructuredContent || cfg.MCPProfile != MCPMinimal {
			t.Errorf("structured=%v profile=%q, want true on minimal", cfg.MCPStructuredContent, cfg.MCPProfile)
		}
	})
	t.Run("user", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", home)
		userPath, err := UserConfigPath()
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, userPath, "mcp:\n  structured_content: true\n")
		cfg, err := Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.MCPStructuredContent {
			t.Error("the user config's mcp.structured_content was not applied")
		}
	})
}
