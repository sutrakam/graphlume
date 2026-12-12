package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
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

// init --force on an index with no invariants or notes to carry sets the old
// index aside as index.db.replaced-<timestamp>, byte for byte, instead of
// deleting it (audit 10).
func TestInitForceSetsTheOldIndexAside(t *testing.T) {
	parallelTest(t)
	root, dbPath := builtProject(t)
	// The log folded into the file, as init's own checkpoint does first.
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecWrite(context.Background(), `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(dbPath) //nolint:gosec // G304: the test's own index
	if err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init", "--force"); err != nil {
		t.Fatalf("init --force: %v\n%s", err, out)
	}
	moved, err := filepath.Glob(dbPath + ".replaced-*")
	if err != nil || len(moved) != 1 {
		t.Fatalf("set-aside copies: %v (%v), want one index.db.replaced-<timestamp>", moved, err)
	}
	got, err := os.ReadFile(moved[0]) //nolint:gosec // G304: a path the glob found
	if err != nil {
		t.Fatal(err)
	}
	// init opens the old index to look for invariants and notes, and SQLite
	// bumps the header's file change counter (bytes 24-27, mirrored at 92-95)
	// on that open; every page is otherwise the old one.
	for _, off := range []int{24, 92} {
		if len(got) >= off+4 && len(old) >= off+4 {
			copy(got[off:off+4], old[off:off+4])
		}
	}
	if !bytes.Equal(got, old) {
		t.Errorf("%s is not the old index byte for byte", moved[0])
	}
	if out, err := run(t, root, "doctor", "--verify-index"); err != nil {
		t.Fatalf("doctor after init --force: %v\n%s", err, out)
	}
}
