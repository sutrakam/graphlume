package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDepsMaxMBDefaultsToFifty(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DepsMaxMB != DefaultDepsMaxMB || DefaultDepsMaxMB != 50 {
		t.Fatalf("DepsMaxMB = %d (default %d), want 50", cfg.DepsMaxMB, DefaultDepsMaxMB)
	}
	if got := cfg.DepsMaxBytes(); got != 50<<20 {
		t.Fatalf("DepsMaxBytes = %d, want %d", got, 50<<20)
	}
}

func TestDepsMaxMBFromUserConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "deps:\n  max_mb: 200\n")
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DepsMaxMB != 200 {
		t.Fatalf("DepsMaxMB = %d, want the user's 200", cfg.DepsMaxMB)
	}
}

func TestDepsMaxMBUserConfigMustBePositive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "deps:\n  max_mb: -5\n")
	if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "deps.max_mb") {
		t.Fatalf("a negative deps.max_mb loaded: %v", err)
	}
}

// TestRepoDepsMaxMBOnlyLowers: .graphlume.yml is untrusted, so it may make
// the cap smaller and never larger, and a value that cannot be a cap is
// ignored out loud rather than allowed to fail every command in the clone.
func TestRepoDepsMaxMBOnlyLowers(t *testing.T) {
	cases := []struct {
		repo     string
		want     int
		warnLike string
	}{
		{repo: "10", want: 10},
		{repo: "500", want: DefaultDepsMaxMB, warnLike: "can only lower"},
		{repo: "0", want: DefaultDepsMaxMB, warnLike: "can only lower"},
		{repo: "-1", want: DefaultDepsMaxMB, warnLike: "can only lower"},
	}
	for _, c := range cases {
		t.Run(c.repo, func(t *testing.T) {
			t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
			repo := t.TempDir()
			writeFile(t, filepath.Join(repo, RepoConfigName), "deps:\n  max_mb: "+c.repo+"\n")
			cfg, err := Load(repo)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.DepsMaxMB != c.want {
				t.Fatalf("DepsMaxMB = %d, want %d", cfg.DepsMaxMB, c.want)
			}
			warned := strings.Join(cfg.Warnings, "\n")
			if c.warnLike == "" && warned != "" {
				t.Fatalf("a lowering cap warned: %s", warned)
			}
			if c.warnLike != "" && !strings.Contains(warned, c.warnLike) {
				t.Fatalf("warnings = %q, want one saying the repository %s", warned, c.warnLike)
			}
		})
	}
}

func TestRepoDepsMaxMBCannotRaiseTheUserCap(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "deps:\n  max_mb: 20\n")
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, RepoConfigName), "deps:\n  max_mb: 40\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DepsMaxMB != 20 {
		t.Fatalf("DepsMaxMB = %d; the repository raised the user's cap of 20", cfg.DepsMaxMB)
	}
}
