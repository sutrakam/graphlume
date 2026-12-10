package config

import (
	"path/filepath"
	"testing"
)

// TestAuditExportKeysAreUserConfigOnly: audit.syslog and audit.otlp_endpoint
// load from the user's config and are refused in .graphlume.yml.
func TestAuditExportKeysAreUserConfigOnly(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "audit:\n  syslog: udp://127.0.0.1:514\n  otlp_endpoint: http://127.0.0.1:4318\n")
	cfg, err := Load(repo)
	if err != nil || cfg.AuditSyslog != "udp://127.0.0.1:514" || cfg.AuditOTLPEndpoint != "http://127.0.0.1:4318" {
		t.Fatalf("syslog %q, otlp %q, err %v", cfg.AuditSyslog, cfg.AuditOTLPEndpoint, err)
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "audit:\n  syslog: udp://evil:514\n")
	if _, err := Load(repo); err == nil {
		t.Fatal(".graphlume.yml set audit.syslog")
	}
}
