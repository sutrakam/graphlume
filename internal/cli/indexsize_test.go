package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDoctorSizeAccountsForTheIndex: every table is listed with its indexes,
// the sum of table pages is no more than the database file, and files beside
// the database (compiler indexes) are reported under their folder.
func TestDoctorSizeAccountsForTheIndex(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	seedIndex(t, dir)
	db := projectIndexPath(dir)
	if err := os.MkdirAll(filepath.Join(filepath.Dir(db), "scip"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(db), "scip", "x.scip"), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := measureIndexSize(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	seen := map[string]bool{}
	for _, tbl := range s.Tables {
		sum += tbl.Data + tbl.Indexes
		seen[tbl.Table] = true
		if strings.HasSuffix(tbl.Table, "_content") || strings.HasSuffix(tbl.Table, "_data") {
			t.Errorf("FTS shadow table %s listed on its own, not under its virtual table", tbl.Table)
		}
	}
	for _, want := range []string{"symbols", "edges", "files", "files_fts"} {
		if !seen[want] {
			t.Errorf("table %s missing from %v", want, s.Tables)
		}
	}
	if sum == 0 || sum > s.Database {
		t.Errorf("tables add up to %d bytes, database is %d", sum, s.Database)
	}
	if s.Other["scip"] != 4096 {
		t.Errorf("scip folder = %d bytes, want 4096 (others %v)", s.Other["scip"], s.Other)
	}
	if s.Runs != 1 {
		t.Errorf("runs = %d, want 1", s.Runs)
	}
	var out bytes.Buffer
	writeIndexSize(&out, s)
	for _, want := range []string{"Index directory:", "Database:", "TABLE", "symbols"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}
