package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/auditfile"
	"github.com/sutrakam/graphlume/internal/config"
)

func writeUserConfigT(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestToolCallAuditExportFile: end to end, audit.export_file in the user's
// config gets one JSON object per audited call, with the schema id, beside
// the audit log; GRAPHLUME_AUDIT_EXPORT_FILE wins over it.
func TestToolCallAuditExportFile(t *testing.T) {
	root := queryFixture(t)
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "from-config.jsonl")
	writeUserConfigT(t, "audit:\n  export_file: "+cfgFile+"\n")
	logPath := filepath.Join(dir, "audit.jsonl")

	if out, err := run(t, root, "tool", "call", "search", "query=MarketingReport", "--audit-log", logPath); err != nil {
		t.Fatalf("tool call: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(readFileT(t, cfgFile)), "\n")
	if len(lines) != 1 {
		t.Fatalf("export holds %d lines, want 1: %q", len(lines), lines)
	}
	var ev map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &ev); err != nil {
		t.Fatal(err)
	}
	if ev["schema"] != auditfile.SchemaID || ev["tool"] != "search" || ev["transport"] != "cli" {
		t.Errorf("export line = %v", ev)
	}

	envFile := filepath.Join(dir, "from-env.jsonl")
	t.Setenv(auditExportEnv, envFile)
	if out, err := run(t, root, "tool", "call", "search", "query=MarketingReport", "--audit-log", logPath); err != nil {
		t.Fatalf("tool call: %v\n%s", err, out)
	}
	if n := strings.Count(readFileT(t, envFile), "\n"); n != 1 {
		t.Errorf("env export holds %d lines, want 1", n)
	}
	if n := strings.Count(readFileT(t, cfgFile), "\n"); n != 1 {
		t.Errorf("config export grew to %d lines while the env named another file", n)
	}
}

// TestToolCallAuditExportOffByDefault: with no export configured, an audited
// call writes the audit log (with the chain's head record) and nothing else.
func TestToolCallAuditExportOffByDefault(t *testing.T) {
	root := queryFixture(t)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.jsonl")
	if out, err := run(t, root, "tool", "call", "search", "query=MarketingReport", "--audit-log", logPath); err != nil {
		t.Fatalf("tool call: %v\n%s", err, out)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if n := e.Name(); n != "audit.jsonl" && n != "audit.lock" && n != "audit.jsonl.head" {
			t.Errorf("unexpected file %s beside the audit log", n)
		}
	}
	if _, ok := auditExportCheck(config.Defaults()); ok {
		t.Error("doctor reports an audit export when none is configured")
	}
}

// TestAuditExportRefusesTheLogItself: an export file naming the audit log
// would double every line into the record; it is refused.
func TestAuditExportRefusesTheLogItself(t *testing.T) {
	root := queryFixture(t)
	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	t.Setenv(auditExportEnv, logPath)
	if _, err := run(t, root, "tool", "call", "search", "query=x", "--audit-log", logPath); err == nil {
		t.Fatal("an export file naming the audit log was accepted")
	}
}

// TestDoctorAuditExportCheck: doctor names the exports in force and fails a
// setting a server would refuse, without creating anything.
func TestDoctorAuditExportCheck(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.RepoRoot = dir
	cfg.AuditSyslog = "udp://127.0.0.1:514"
	cfg.AuditExportFile = filepath.Join("out", "audit-export.jsonl")
	c, ok := auditExportCheck(cfg)
	if !ok || c.Status != "ok" || !strings.Contains(c.Detail, "syslog udp://127.0.0.1:514") ||
		!strings.Contains(c.Detail, filepath.Join(dir, "out", "audit-export.jsonl")) || !strings.Contains(c.Detail, auditfile.SchemaID) {
		t.Errorf("check = %+v", c)
	}
	if _, err := os.Stat(filepath.Join(dir, "out")); err == nil {
		t.Error("doctor created the export directory")
	}

	bad := cfg
	bad.AuditSyslog = "ftp://h:1"
	if c, _ := auditExportCheck(bad); c.Status != "fail" || !strings.Contains(c.Detail, "audit.syslog") {
		t.Errorf("bad syslog: %+v", c)
	}
	blocker := filepath.Join(dir, "plain")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bad = cfg
	bad.AuditExportFile = filepath.Join(blocker, "x.jsonl")
	if c, _ := auditExportCheck(bad); c.Status != "fail" || !strings.Contains(c.Detail, "not a directory") {
		t.Errorf("bad file: %+v", c)
	}
}
