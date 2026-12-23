package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAuditRotationDefaults: with no setting the log rotates at 100 MB and
// nothing rotated is removed. Deleting audit records is the user's choice.
func TestAuditRotationDefaults(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuditMaxMB != DefaultAuditMaxMB || DefaultAuditMaxMB != 100 {
		t.Errorf("audit.max_mb = %d (default %d), want 100", cfg.AuditMaxMB, DefaultAuditMaxMB)
	}
	if cfg.AuditMaxBackups != 0 || cfg.AuditRetentionDays != 0 {
		t.Errorf("max_backups %d, retention_days %d by default; nothing rotated may be removed unless the user asks",
			cfg.AuditMaxBackups, cfg.AuditRetentionDays)
	}
}

// TestAuditRotationIsUserConfigOnly: audit.max_mb, max_backups and
// retention_days come from the user's config. A repository cannot set them:
// it must not be able to shorten the record of what an agent read from it.
func TestAuditRotationIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)

	writeFile(t, filepath.Join(cfgHome, "config.yml"), "audit:\n  max_mb: 20\n  max_backups: 7\n  retention_days: 90\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuditMaxMB != 20 || cfg.AuditMaxBackups != 7 || cfg.AuditRetentionDays != 90 {
		t.Errorf("audit settings = %d MB, %d backups, %d days; want 20, 7, 90",
			cfg.AuditMaxMB, cfg.AuditMaxBackups, cfg.AuditRetentionDays)
	}

	writeFile(t, filepath.Join(repo, RepoConfigName), "audit:\n  max_backups: 1\n  retention_days: 1\n")
	if _, err := Load(repo); err == nil || !strings.Contains(err.Error(), "audit") {
		t.Fatalf(".graphlume.yml set audit rotation (err %v); a repository must not bound its own audit log", err)
	}
}

func TestAuditRotationSettingsAreBounded(t *testing.T) {
	for _, tc := range []struct {
		yaml string
		want string
	}{
		{"audit:\n  max_mb: -1\n", "audit.max_mb"},
		{"audit:\n  max_mb: 10241\n", "audit.max_mb"},
		{"audit:\n  max_backups: -1\n", "audit.max_backups"},
		{"audit:\n  max_backups: 10001\n", "audit.max_backups"},
		{"audit:\n  retention_days: -1\n", "audit.retention_days"},
		{"audit:\n  retention_days: 36501\n", "audit.retention_days"},
	} {
		cfgHome := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
		writeFile(t, filepath.Join(cfgHome, "config.yml"), tc.yaml)
		if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: err %v, want one naming %s", tc.yaml, err, tc.want)
		}
	}
}

func TestUIIdleExitFromUserConfig(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
	if err := os.WriteFile(filepath.Join(cfgHome, "config.yml"), []byte("ui:\n  idle_exit: 45m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.UIIdleExitDuration(); got != 45*time.Minute {
		t.Errorf("ui.idle_exit = %v, want 45m", got)
	}
}
