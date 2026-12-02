package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeSQL(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT  a\n\t FROM t INDEXED BY idx_t WHERE x IN (?, ?,?)": "SELECT a FROM t INDEXED BY idx_t WHERE x IN (?)",
		"SELECT a FROM t WHERE x IN (?)":                            "SELECT a FROM t WHERE x IN (?)",
	} {
		if got := normalizeSQL(in); got != want {
			t.Errorf("normalizeSQL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSQLCaptureRecordsIndexedByQueriesOnce(t *testing.T) {
	dir := t.TempDir()
	setObserveConfigForTesting(t, observeConfig{sqlCapture: dir})
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`CREATE TABLE t (x INTEGER)`, `CREATE INDEX idx_t ON t(x)`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM t INDEXED BY idx_t WHERE x IN (?, ?)`, 1, 2).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "indexed-by-*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("capture files = %v", files)
	}
	b, err := os.ReadFile(files[0]) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := `{"site":"store.TestSQLCaptureRecordsIndexedByQueriesOnce","sql":"SELECT count(*) FROM t INDEXED BY idx_t WHERE x IN (?)"}`
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("captured:\n%s\nwant one line:\n%s", b, want)
	}
}
