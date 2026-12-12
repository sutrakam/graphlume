package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

var staleToken = "hf_" + strings.Repeat("aBcD", 9) + "ab"

// staleRedactionIndex indexes a project holding one vendor token, then makes
// its index look like one written under older redaction rules: the stored
// text holds the token as it is on disk, and the committed run records
// redactor version 1.
func staleRedactionIndex(t *testing.T) (root string, db *store.DB) {
	t.Helper()
	root = isolate(t)
	src := "package a\nvar k = \"" + staleToken + "\"\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"init", "index"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	raw := func(path, text string) string {
		if path == "a.go" {
			return src
		}
		return text
	}
	changes, err := reg.StoredFileTextChanges(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.RewriteStoredFileText(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().ExecContext(ctx, `UPDATE index_runs SET redactor_version = 1 WHERE committed = 1`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(storedText(t, db, "a.go"), staleToken) {
		t.Fatal("setup: the stored text should hold the raw token")
	}
	return root, db
}

func committedRedactorVersion(t *testing.T, db *store.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRowContext(context.Background(),
		`SELECT redactor_version FROM index_runs WHERE committed = 1`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestReRedactRewritesOldIndexOnce(t *testing.T) {
	parallelTest(t)
	_, db := staleRedactionIndex(t)
	ctx := context.Background()
	n, err := reRedactIfStale(ctx, db)
	if err != nil || n != 1 {
		t.Fatalf("want 1 file rewritten, got %d, %v", n, err)
	}
	if strings.Contains(storedText(t, db, "a.go"), staleToken) {
		t.Fatal("token still searchable")
	}
	if v := committedRedactorVersion(t, db); v != security.RedactorVersion {
		t.Fatalf("redactor_version = %d, want %d", v, security.RedactorVersion)
	}
	n, err = reRedactIfStale(ctx, db)
	if err != nil || n != 0 {
		t.Fatalf("second run must be a no-op, got %d, %v", n, err)
	}
}

// TestIndexReRedactsAStaleIndex: the writable open of `index` runs the
// rewrite, even when no file changed on disk.
func TestIndexReRedactsAStaleIndex(t *testing.T) {
	parallelTest(t)
	root, db := staleRedactionIndex(t)
	_ = db.Close()
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	ctx := context.Background()
	db2, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()
	if strings.Contains(storedText(t, db2, "a.go"), staleToken) {
		t.Fatal("token still searchable after index")
	}
	if v := committedRedactorVersion(t, db2); v != security.RedactorVersion {
		t.Fatalf("redactor_version = %d, want %d", v, security.RedactorVersion)
	}
}

// TestFreshIndexRecordsTheCurrentRedactor: an index built now is not
// rewritten on its next open.
func TestFreshIndexRecordsTheCurrentRedactor(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"init", "index"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	db, err := store.Open(context.Background(), store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := committedRedactorVersion(t, db); v != security.RedactorVersion {
		t.Fatalf("redactor_version = %d, want %d", v, security.RedactorVersion)
	}
}
