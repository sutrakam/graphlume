package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/internal/tee"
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

// oldRulesFiles are configuration files whose credentials the rules before
// version 3 left as they were, each with one made-up value.
func oldRulesFiles() (files map[string]string, values []string) {
	files = map[string]string{}
	for _, f := range []struct{ value, path, text string }{
		{"wqjxvorpalk7", "Dockerfile", "FROM alpine\nENV DB_PASSWORD %\n"},
		{"zvyqmimsyjub8", "settings.xml", "<settings>\n<password>%</password>\n</settings>\n"},
		{"kqzborogrove9", "deploy.yaml", "env:\n- name: DB_PASSWORD\n  value: %\n"},
		{"xjqslithytov5", "manifest.yaml", "kind: Secret\ndata:\n  foo: %\n"},
		{"vwqgimblewab6", "api.http", "GET https://e.com/a\nAuthorization: Bearer %\n"},
	} {
		files[f.path] = strings.ReplaceAll(f.text, "%", f.value)
		values = append(values, f.value)
	}
	return files, values
}

// TestUpgradeLeavesNoOldText: an index and a command log written under the
// older rules hold nothing of a value the current ones redact once `index`
// has run: not in the served text, not in the full-text indexes, not
// compressed or plain in any page of the database file or its write-ahead
// log, not in the log.
func TestUpgradeLeavesNoOldText(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	files, values := oldRulesFiles()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []string{"init", "index"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	ctx := context.Background()
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	changes, err := reg.StoredFileTextChanges(ctx, func(path, text string) string {
		if raw, ok := files[path]; ok {
			return raw
		}
		return text
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.RewriteStoredFileText(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().ExecContext(ctx, `UPDATE index_runs SET redactor_version = 2 WHERE committed = 1`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(root, filepath.FromSlash(tee.Dir), "20260101-000000-0123abcd.log")
	if err := os.MkdirAll(filepath.Dir(logFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, []byte(files["manifest.yaml"]), 0o600); err != nil {
		t.Fatal(err)
	}

	// The full-text segments hold the words in plain, so a file that was not
	// cleaned shows them. Without this the test would prove nothing.
	if found := rawValues(t, root, values); len(found) != len(values) {
		t.Fatalf("setup: the old index's files hold %v, want all of %v", found, values)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if found := rawValues(t, root, values); len(found) != 0 {
		t.Errorf("still in a file under %s: %v", IndexDir, found)
	}

	db, err = store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := committedRedactorVersion(t, db); v != security.RedactorVersion {
		t.Errorf("redactor_version = %d, want %d", v, security.RedactorVersion)
	}
	for name := range files {
		for _, v := range values {
			if strings.Contains(storedText(t, db, name), v) {
				t.Errorf("%s: %s is still stored", name, v)
			}
		}
	}
	for _, v := range values {
		for _, table := range []string{"files_fts", "defs_fts"} {
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE `+table+` MATCH ?`, v).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Errorf("%s still matches %s", table, v)
			}
		}
		if out, _ := run(t, root, "search", v); strings.Contains(strings.ReplaceAll(out, "\""+v+"\"", ""), v+"\n") {
			t.Errorf("search prints %s:\n%s", v, out)
		}
	}
}

// rawValues are the values found in the bytes of any file under the index's
// directory.
func rawValues(t *testing.T, root string, values []string) []string {
	t.Helper()
	found := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(root, IndexDir), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		for _, v := range values {
			// FTS5 stores a word without the letters it shares with the start
			// of the word before it, and the tokenizer may part the digit.
			if strings.Contains(string(b), v[3:len(v)-1]) {
				found[v] = true
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(found))
	for v := range found {
		out = append(out, v)
	}
	return out
}

// TestInterruptedCleanUpIsFinished: a process that died after the rows were
// redacted and before the file was cleaned leaves a mark, and the next
// writable open cleans it.
func TestInterruptedCleanUpIsFinished(t *testing.T) {
	parallelTest(t)
	_, db := staleRedactionIndex(t)
	ctx := context.Background()
	reg := registry.New(db)
	if _, err := reg.RewriteStoredText(ctx, redactStoredFileText, security.RedactorVersion); err != nil {
		t.Fatal(err)
	}
	if v := committedRedactorVersion(t, db); v != -security.RedactorVersion {
		t.Fatalf("redactor_version = %d before the clean-up, want %d", v, -security.RedactorVersion)
	}
	if _, err := reRedactIfStale(ctx, db); err != nil {
		t.Fatal(err)
	}
	if v := committedRedactorVersion(t, db); v != security.RedactorVersion {
		t.Fatalf("redactor_version = %d, want %d", v, security.RedactorVersion)
	}
}

// TestInterruptedFixIsFinished: `doctor --secrets --fix` redacts the rows of an
// index at the current version, and a reader keeps the old text in its log.
// The index must not read as cleaned, and the next writable open cleans it.
func TestInterruptedFixIsFinished(t *testing.T) {
	parallelTest(t)
	root, db := staleRedactionIndex(t)
	ctx := context.Background()
	if _, err := db.Writer().ExecContext(ctx, `UPDATE index_runs SET redactor_version = ? WHERE committed = 1`, security.RedactorVersion); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	reader, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	rows, err := reader.QueryContext(ctx, `SELECT path FROM files`)
	if err != nil || !rows.Next() {
		t.Fatalf("setup: no file to read: %v", err)
	}
	out, err := run(t, root, "doctor", "--secrets", "--fix")
	if err == nil {
		t.Fatalf("the fix says it is complete while a reader holds the old text:\n%s", out)
	}
	if v := committedRedactorVersion(t, reader); v != -security.RedactorVersion {
		t.Fatalf("redactor_version = %d with the clean-up unfinished, want %d", v, -security.RedactorVersion)
	}
	_ = rows.Close()
	_ = reader.Close()
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if left := rawValues(t, root, []string{staleToken}); len(left) > 0 {
		t.Fatalf("the index still holds %v", left)
	}
}
