package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An index that fails its integrity check is never deleted: init moves it to
// index.db.damaged-<timestamp>, byte for byte, and builds a new one beside it
// (audit 10). The automatic repair after a git hook (selfHealIndex) moves it
// the same way, through setAsideIfCorrupt.
func TestADamagedIndexIsQuarantinedNotDeleted(t *testing.T) {
	parallelTest(t)
	root, dbPath := builtProject(t)
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	damaged := []byte(strings.Repeat("this is not sqlite ", 500))
	if err := os.WriteFile(dbPath, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "index"); err == nil {
		t.Fatalf("index succeeded on a damaged index:\n%s", out)
	}
	if got, err := os.ReadFile(dbPath); err != nil || !bytes.Equal(got, damaged) { //nolint:gosec // G304: the test's own index
		t.Fatalf("a refused index changed the damaged file (%v)", err)
	}
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	moved, err := filepath.Glob(dbPath + ".damaged-*")
	if err != nil || len(moved) != 1 {
		t.Fatalf("set-aside copies: %v (%v), want one index.db.damaged-<timestamp>", moved, err)
	}
	if got, err := os.ReadFile(moved[0]); err != nil || !bytes.Equal(got, damaged) { //nolint:gosec // G304: a path the glob found
		t.Errorf("%s is not the damaged file byte for byte (%v)", moved[0], err)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index after init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "doctor", "--verify-index"); err != nil {
		t.Fatalf("doctor after the rebuild: %v\n%s", err, out)
	}
}
