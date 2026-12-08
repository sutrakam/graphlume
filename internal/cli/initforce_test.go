package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func addInvariant(t *testing.T, root, title string) {
	t.Helper()
	if out, err := run(t, root, "invariant", "add", "--target", "*", "--title", title, "--body", "keep handlers free of SQL"); err != nil {
		t.Fatalf("invariant add: %v\n%s", err, out)
	}
}

func listInvariants(t *testing.T, root string) string {
	t.Helper()
	out, err := run(t, root, "invariant", "list", "--status", "all")
	if err != nil {
		t.Fatalf("invariant list: %v\n%s", err, out)
	}
	return out
}

func TestInitForceKeepsInvariants(t *testing.T) {
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	addInvariant(t, root, "no-db-in-handlers")
	out, err := run(t, root, "init", "--force")
	if err != nil {
		t.Fatalf("init --force: %v\n%s", err, out)
	}
	if got := listInvariants(t, root); !strings.Contains(got, "no-db-in-handlers") {
		t.Fatalf("invariant lost: %s", got)
	}
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	if !fileExists(dbPath + ".pre-force") {
		t.Fatal("index.db.pre-force must be kept until the next successful index")
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if fileExists(dbPath + ".pre-force") {
		t.Fatal("index.db.pre-force must go after a successful index")
	}
	if got := listInvariants(t, root); !strings.Contains(got, "no-db-in-handlers") {
		t.Fatalf("invariant lost after index: %s", got)
	}
}

// An index with no invariants is replaced as before: no failure, and no
// empty pre-force copy beside it.
func TestInitForceWithoutInvariantsKeepsNoCopy(t *testing.T) {
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "init", "--force"); err != nil {
		t.Fatalf("init --force: %v\n%s", err, out)
	}
	if fileExists(filepath.Join(root, IndexDir, IndexFile) + ".pre-force") {
		t.Fatal("an index with no invariants must not leave index.db.pre-force")
	}
}

func TestPullForceKeepsInvariantsAndBak(t *testing.T) {
	skipWithoutGitOrSh(t)
	root := indexedRepo(t)
	art := exportTo(t, root)
	addInvariant(t, root, "no-db-in-handlers")

	raw, err := os.ReadFile(filepath.Join(art, "index.db"))
	must(t, err)
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	candidate := filepath.Join(root, IndexDir, "candidate.db")
	must(t, os.WriteFile(candidate, raw, 0o600))
	if err := installIndex(context.Background(), candidate, dbPath); err != nil {
		t.Fatalf("install: %v", err)
	}
	if got := listInvariants(t, root); !strings.Contains(got, "no-db-in-handlers") {
		t.Fatalf("invariant lost on install: %s", got)
	}
	if !fileExists(dbPath + ".bak") {
		t.Fatal("index.db.bak must be kept until the next successful index")
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if fileExists(dbPath + ".bak") {
		t.Fatal("index.db.bak must go after a successful index")
	}
}
