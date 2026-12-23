package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A directory name with '#', '?' or '%' must not truncate or reroute the DSN.
func TestOpenPathWithURISpecials(t *testing.T) {
	for _, name := range []string{"a#b", "a?b", "a%41b"} {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "index.db")
		db, err := Open(context.Background(), Options{Path: p})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := db.Exec(`CREATE TABLE t(x)`); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = db.Close()
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s: database not at the requested path: %v", name, err)
		}
	}
}
