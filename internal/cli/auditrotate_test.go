package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestToolCallAuditLogRotatesAtUserMaxMB: end to end, audit.max_mb in the
// user's config is the size `tool call --audit-log` rotates at, the log is
// locked through audit.lock beside it, and the rotated file keeps what the log
// held.
func TestToolCallAuditLogRotatesAtUserMaxMB(t *testing.T) {
	root := queryFixture(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("audit:\n  max_mb: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.jsonl")
	// A log one line short of 1 MiB: the next event takes it past.
	line := `{"time":"2026-11-12T09:00:00Z","transport":"cli","tool":"search","duration_ms":1,"outcome":"ok","result_bytes":1}` + "\n"
	full := strings.Repeat(line, (1<<20)/len(line))
	if err := os.WriteFile(logPath, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}

	if out, err := run(t, root, "tool", "call", "search", "query=MarketingReport", "--audit-log", logPath); err != nil {
		t.Fatalf("tool call: %v\n%s", err, out)
	}

	if _, err := os.Stat(filepath.Join(dir, "audit.lock")); err != nil {
		t.Errorf("no audit.lock beside the log: %v", err)
	}
	rotated, _ := filepath.Glob(filepath.Join(dir, "audit-*.jsonl"))
	if len(rotated) != 1 {
		t.Fatalf("rotated files = %v, want one", rotated)
	}
	// The rotated file keeps what the log held, then the seal the audit
	// chain adds at rotation.
	got := readFileT(t, rotated[0])
	if !strings.HasPrefix(got, full) {
		t.Errorf("the rotated file holds %d bytes, want the %d the log held first", len(got), len(full))
	}
	if seal := strings.TrimPrefix(got, full); strings.Count(seal, "\n") != 1 || !strings.Contains(seal, `"event":"`+auditfile.SealEvent+`"`) {
		t.Errorf("after the log's lines the rotated file holds %q, want one seal line", seal)
	}
	current := strings.Split(strings.TrimSpace(readFileT(t, logPath)), "\n")
	if len(current) != 1 || !strings.Contains(current[0], `"tool":"search"`) {
		t.Errorf("the new log holds %q, want the one new event", current)
	}
}

func TestAuditOptionsFromUserConfig(t *testing.T) {
	parallelTest(t)
	cfg := config.Defaults()
	cfg.AuditMaxMB, cfg.AuditMaxBackups, cfg.AuditRetentionDays = 20, 7, 90
	got := auditOptions(cfg)
	if got.MaxBytes != 20<<20 || got.MaxBackups != 7 || got.MaxAge != 90*24*time.Hour {
		t.Errorf("auditOptions = %+v, want 20 MiB, 7 backups, 90 days", got)
	}
	if def := auditOptions(config.Defaults()); def.MaxBytes != 100<<20 || def.MaxBackups != 0 || def.MaxAge != 0 {
		t.Errorf("default auditOptions = %+v, want 100 MiB and nothing removed", def)
	}
}
