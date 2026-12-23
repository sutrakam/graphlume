package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestComplianceMinRetention: with audit.compliance on, a retention under 365
// days is refused when the file is read; 365 and "keep everything" load.
func TestComplianceMinRetention(t *testing.T) {
	load := func(yaml string) (Config, error) {
		home := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", home)
		writeFile(t, filepath.Join(home, "config.yml"), yaml)
		return Load(t.TempDir())
	}
	_, err := load("audit:\n  compliance: true\n  retention_days: 90\n")
	if err == nil || !strings.Contains(err.Error(), "audit.retention_days") || !strings.Contains(err.Error(), "365") {
		t.Fatalf("90 days under compliance: err = %v, want a refusal naming audit.retention_days and 365", err)
	}
	for _, y := range []string{
		"audit:\n  compliance: true\n  retention_days: 365\n",
		"audit:\n  compliance: true\n",
		"audit:\n  retention_days: 90\n",
	} {
		if _, err := load(y); err != nil {
			t.Errorf("%q: %v", y, err)
		}
	}
	cfg, err := load("audit:\n  compliance: true\n  syslog: udp://127.0.0.1:514\n  otlp_endpoint: http://127.0.0.1:4318\n")
	if err != nil || !cfg.AuditCompliance || cfg.AuditSyslog != "udp://127.0.0.1:514" || cfg.AuditOTLPEndpoint != "http://127.0.0.1:4318" {
		t.Errorf("cfg = %v %q %q, err %v", cfg.AuditCompliance, cfg.AuditSyslog, cfg.AuditOTLPEndpoint, err)
	}
}
