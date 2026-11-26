package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestToolCallAuditLogNeverHoldsArguments: end to end through `tool call
// --audit-log`, the file holds no argument value, and the salt that makes its
// hashes comparable is kept in the user's config directory, owner-only.
func TestToolCallAuditLogNeverHoldsArguments(t *testing.T) {
	root, logPath := recordedCalls(t)
	data, err := os.ReadFile(logPath) //nolint:gosec // test path under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"MarketingReport", "Save", `"arguments"`} {
		if strings.Contains(string(data), private) {
			t.Errorf("the audit log contains %q:\n%s", private, data)
		}
	}
	if !strings.Contains(string(data), `"arg_hash"`) || !strings.Contains(string(data), `"arg_shape"`) {
		t.Errorf("events lack the argument hash and shape:\n%s", data)
	}

	salt := filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "audit.salt")
	fi, err := os.Stat(salt)
	if err != nil {
		t.Fatalf("no persistent salt beside the user config: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("salt mode = %v, want 0600", fi.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir, "audit.salt")); err == nil {
		t.Error("the salt must not live in the repository")
	}

	// The same call twice, in two processes' worth of server, hashes the same.
	for i := 0; i < 2; i++ {
		if out, err := run(t, root, "tool", "call", "search", "query=MarketingReport", "--audit-log", logPath); err != nil {
			t.Fatalf("tool call: %v\n%s", err, out)
		}
	}
	lines := strings.Split(strings.TrimSpace(readFileT(t, logPath)), "\n")
	last, prev := lines[len(lines)-1], lines[len(lines)-2]
	if hashOf(last) == "" || hashOf(last) != hashOf(prev) {
		t.Errorf("the same call hashed differently across runs:\n%s\n%s", prev, last)
	}
}

func readFileT(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // test path under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func hashOf(line string) string {
	const key = `"arg_hash":"`
	i := strings.Index(line, key)
	if i < 0 {
		return ""
	}
	rest := line[i+len(key):]
	if j := strings.IndexByte(rest, '"'); j >= 0 {
		return rest[:j]
	}
	return ""
}

// TestStatsPurgeArgsRewritesOldLogs: stats says once a log holds events from
// before 1.0.1, --purge-args removes their arguments in place, keeps the file
// owner-only, and the note is gone afterwards.
func TestStatsPurgeArgsRewritesOldLogs(t *testing.T) {
	root := isolate(t)
	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	old := `{"time":"2026-11-12T09:00:00Z","transport":"mcp","tool":"context","arguments":{"task":"rotate-the-billing-key"},"duration_ms":4,"outcome":"ok","result_bytes":10}
{"time":"2026-11-12T09:01:00Z","transport":"mcp","tool":"search","arguments":"{\"query\":\"sk_live_51HcanaryCANARY","arguments_truncated":true,"duration_ms":4,"outcome":"ok","result_bytes":10}
`
	if err := os.WriteFile(logPath, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, root, "stats", logPath)
	if err != nil {
		t.Fatalf("stats: %v\n%s", err, out)
	}
	if !strings.Contains(flat(out), "2 event(s) in this log were written by a GraphLume version before 1.0.1") ||
		!strings.Contains(out, "--purge-args") {
		t.Errorf("stats did not note the old events:\n%s", out)
	}
	if strings.Contains(out, "rotate-the-billing-key") {
		t.Errorf("stats printed an argument value:\n%s", out)
	}

	if out, err := run(t, root, "stats", "--purge-args", "-"); err == nil {
		t.Errorf("--purge-args on standard input should be refused:\n%s", out)
	}
	out, err = run(t, root, "stats", "--purge-args", logPath)
	if err != nil {
		t.Fatalf("stats --purge-args: %v\n%s", err, out)
	}
	if !strings.Contains(out, "removed the arguments from 2 event(s)") {
		t.Errorf("unexpected purge output:\n%s", out)
	}
	data := readFileT(t, logPath)
	for _, private := range []string{"rotate-the-billing-key", "sk_live_51HcanaryCANARY", `"arguments`} {
		if strings.Contains(data, private) {
			t.Errorf("the purged log still contains %q:\n%s", private, data)
		}
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(logPath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("purged log mode = %v (%v), want 0600", fi.Mode().Perm(), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(logPath), ".audit.jsonl.purge-*")); len(left) > 0 {
		t.Errorf("purge left temporary files: %v", left)
	}

	out, err = run(t, root, "stats", logPath)
	if err != nil {
		t.Fatalf("stats after purge: %v\n%s", err, out)
	}
	if strings.Contains(out, "before 1.0.1") {
		t.Errorf("the note survived the purge:\n%s", out)
	}
	if !strings.Contains(flat(out), "2 call(s) from") {
		t.Errorf("the purge lost events:\n%s", out)
	}
}
