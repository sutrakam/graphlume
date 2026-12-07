package store

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Side-database migrations read the schema version and then write, so they
// begin on the writer connection, which takes the write lock at BEGIN.
func TestSideDatabaseMigrationsUseTheWriter(t *testing.T) {
	re := regexp.MustCompile(`\bdb\.BeginTx\(`)
	files, err := filepath.Glob("*_schema.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no *_schema.go files found")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if re.MatchString(line) {
				t.Errorf("%s:%d begins a migration on the reader pool; use db.BeginWrite(ctx)", f, i+1)
			}
		}
	}
}

// The index's own migrations write too. Migrate is handed the reader pool by
// its callers, so it takes the writer (writerOf) and nothing in migrate.go
// writes or begins a transaction on db.
func TestIndexMigrationsUseTheWriter(t *testing.T) {
	b, err := os.ReadFile("migrate.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	re := regexp.MustCompile(`\bdb\.(BeginTx|ExecContext|Exec|Begin)\(`)
	for i, line := range strings.Split(src, "\n") {
		if re.MatchString(line) {
			t.Errorf("migrate.go:%d writes on the pool it was handed; use the writer (writerOf)", i+1)
		}
	}
	if !strings.Contains(src, "w := writerOf(db)") {
		t.Error("Migrate does not take the writer pool (writerOf)")
	}
}
