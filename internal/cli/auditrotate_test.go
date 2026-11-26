package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A rename-style rotation (logrotate's default) moves the log aside; the next
// write goes to a new file at the configured path, not to the rotated one.
func TestAuditLogFollowsARenameRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	f, err := openAuditFile(path)
	if err != nil {
		t.Fatal(err)
	}
	w := &reopeningFile{path: path, f: f} // checkEvery 0: every write checks
	defer func() { _ = w.Close() }()
	if _, err := w.Write([]byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("two\n")); err != nil {
		t.Fatal(err)
	}
	rotated, _ := os.ReadFile(path + ".1")
	current, _ := os.ReadFile(path)
	if strings.TrimSpace(string(rotated)) != "one" || strings.TrimSpace(string(current)) != "two" {
		t.Fatalf("rotated %q, current %q", rotated, current)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the reopened log is not owner-only: %v %v", fi, err)
	}
}
