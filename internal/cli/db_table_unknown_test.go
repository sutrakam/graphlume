package cli

import (
	"strings"
	"testing"
)

// TestDBTableUnknownNamesTheKnownTables: an unknown table is answered with
// the tables the index does hold, declared ones included, never with an
// empty list.
func TestDBTableUnknownNamesTheKnownTables(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":                  "module example.com/m\n\ngo 1.22\n",
		"main.go":                 "package main\n\nfunc main() {}\n",
		"migrations/001_init.sql": "CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT);\n",
	})
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	_, err := run(t, root, "db", "table", "nosuch")
	if err == nil || !strings.Contains(err.Error(), "widgets") {
		t.Errorf("db table nosuch: %v", err)
	}
	if out, err := run(t, root, "db", "table", "widgets"); err != nil {
		t.Errorf("db table widgets (declared, never accessed): %v\n%s", err, out)
	}

	empty := isolate(t)
	writeFiles(t, empty, map[string]string{"go.mod": "module example.com/e\n\ngo 1.22\n", "main.go": "package main\n\nfunc main() {}\n"})
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, empty, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	_, err = run(t, empty, "db", "table", "nosuch")
	if err == nil || strings.Contains(err.Error(), "include ") || !strings.Contains(err.Error(), "no tables") {
		t.Errorf("db table nosuch with no tables: %v", err)
	}
}
