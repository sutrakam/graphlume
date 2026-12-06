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
