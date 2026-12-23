package store

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Writes on a *store.DB, the side databases' migrations included, are checked
// by type in internal/archtest (writer_test.go). This file keeps the one case
// that check cannot see: that Migrate looks the writer up at all.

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
