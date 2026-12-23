package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestACaseOnlyRenameLeavesOneFile: on a case-insensitive file system
// (macOS, Windows) Foo.go renamed to foo.go is the same file under a new
// name. The incremental index must end with one file and its symbols once,
// not both spellings.
func TestACaseOnlyRenameLeavesOneFile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "Foo.go"), []byte("package p\n\nfunc Hello() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if err := os.Rename(filepath.Join(root, "Foo.go"), filepath.Join(root, "foo.go")); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	out, err := run(t, root, "query", "SELECT path FROM files WHERE lower(path) = 'foo.go' AND index_run_id = :run")
	if err != nil {
		t.Fatalf("query: %v\n%s", err, out)
	}
	if strings.Count(out, "oo.go") != 1 || !strings.Contains(out, "foo.go") {
		t.Errorf("after a case-only rename the index holds:\n%s\nwant only foo.go", out)
	}
	sym, err := run(t, root, "query", "SELECT count(*) AS n FROM symbols WHERE name = 'Hello' AND index_run_id = :run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sym, "\n1") {
		t.Errorf("Hello indexed other than once:\n%s", sym)
	}
}
