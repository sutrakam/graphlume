package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestIndexImportRoundTrip: an `index export` directory installs into another
// checkout of the same commit, answers queries, keeps the target's
// invariants, is refused over an existing index without --force, and
// --update catches the index up with the working tree.
func TestIndexImportRoundTrip(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	dir := exportTo(t, root)

	if out, err := run(t, root, "index", "import", dir); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("import replaced an existing index without --force: %v\n%s", err, out)
	}
	if _, err := run(t, root, "index", "import"); err == nil {
		t.Fatal("import without DIR must be a usage error")
	}

	other := cloneOf(t, root)
	out, err := run(t, other, "index", "import", dir)
	if err != nil {
		t.Fatalf("import: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Installed") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if callers, err := run(t, other, "callers", "Save"); err != nil || !strings.Contains(callers, "Create") {
		t.Errorf("the imported index does not answer: %v\n%s", err, callers)
	}
	if doc, err := run(t, other, "doctor", "--verify-index"); err != nil {
		t.Errorf("doctor --verify-index: %v\n%s", err, doc)
	}

	// Invariants written here survive an import over the index (--force).
	addInvariant(t, other, "no-db-in-handlers")
	if out, err := run(t, other, "index", "import", "--force", "--update", dir); err != nil {
		t.Fatalf("import --force --update: %v\n%s", err, out)
	}
	if got := listInvariants(t, other); !strings.Contains(got, "no-db-in-handlers") {
		t.Errorf("invariant lost by import: %s", got)
	}
	entries, _ := os.ReadDir(filepath.Join(other, IndexDir))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".import-") {
			t.Errorf("staging leftover %s", e.Name())
		}
	}

	// A directory that was altered, or carries an extra file, is refused.
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, other, "index", "import", "--force", dir); err == nil || !strings.Contains(err.Error(), "extra.txt") {
		t.Fatalf("an extra file must be refused: %v\n%s", err, out)
	}
	_ = os.Remove(filepath.Join(dir, "extra.txt"))
	f, err := os.OpenFile(filepath.Join(dir, "index.db"), os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, _ = f.WriteString("tamper")
	_ = f.Close()
	if out, err := run(t, other, "index", "import", "--force", dir); err == nil {
		t.Fatalf("a tampered index.db must be refused:\n%s", out)
	}
}

// TestSnapshotPullUpdate: --update runs the incremental index after the install.
func TestSnapshotPullUpdate(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	snap := packTo(t, root)
	other := cloneOf(t, root)
	writeFiles(t, other, map[string]string{"shop.go": artifactFixtureSrc + "\nfunc Later() int { return Save() }\n"})
	if out, err := run(t, other, "snapshot", "pull", "--from", snap, "--update"); err != nil {
		t.Fatalf("pull --update: %v\n%s", err, out)
	}
	if callers, _ := run(t, other, "callers", "Save"); !strings.Contains(callers, "Later") {
		t.Errorf("--update did not index the working tree:\n%s", callers)
	}
}
