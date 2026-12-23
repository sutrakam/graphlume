package config

import (
	"path/filepath"
	"testing"
)

// TestAuditExportKeysAreUserConfigOnly: audit.syslog, audit.otlp_endpoint and
// audit.export_file load from the user's config and are refused in
// .graphlume.yml.
func TestAuditExportKeysAreUserConfigOnly(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "audit:\n  syslog: udp://127.0.0.1:514\n  otlp_endpoint: http://127.0.0.1:4318\n  export_file: /var/log/graphlume/audit.jsonl\n")
	cfg, err := Load(repo)
	if err != nil || cfg.AuditSyslog != "udp://127.0.0.1:514" || cfg.AuditOTLPEndpoint != "http://127.0.0.1:4318" {
		t.Fatalf("syslog %q, otlp %q, err %v", cfg.AuditSyslog, cfg.AuditOTLPEndpoint, err)
	}
	if cfg.AuditExportFile != "/var/log/graphlume/audit.jsonl" {
		t.Fatalf("export_file %q", cfg.AuditExportFile)
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "audit:\n  syslog: udp://evil:514\n")
	if _, err := Load(repo); err == nil {
		t.Fatal(".graphlume.yml set audit.syslog")
	}
}

// TestAuditExportFileIsOffByDefault: with no audit: block nothing is exported.
func TestAuditExportFileIsOffByDefault(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	cfg, err := Load(repo)
	if err != nil || cfg.AuditExportFile != "" || cfg.AuditSyslog != "" || cfg.AuditOTLPEndpoint != "" {
		t.Fatalf("export %q syslog %q otlp %q, err %v", cfg.AuditExportFile, cfg.AuditSyslog, cfg.AuditOTLPEndpoint, err)
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "audit:\n  export_file: /tmp/x.jsonl\n")
	if _, err := Load(repo); err == nil {
		t.Fatal(".graphlume.yml set audit.export_file")
	}
}
