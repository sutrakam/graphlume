package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHeaderSuspect pins the O(1) check a server runs on every start: a
// healthy index passes, and a file that is not SQLite or was cut short
// mid-page is suspect, so the full quick check runs on it at once.
func TestHeaderSuspect(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, db.Writer(), time.Now().Unix); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if s, why := HeaderSuspect(path); s {
		t.Fatalf("healthy index is suspect: %s", why)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cut := filepath.Join(dir, "cut.db")
	if err := os.WriteFile(cut, b[:len(b)-100], 0o600); err != nil {
		t.Fatal(err)
	}
	if s, _ := HeaderSuspect(cut); !s {
		t.Error("a file cut short mid-page is not suspect")
	}
	junk := filepath.Join(dir, "junk.db")
	if err := os.WriteFile(junk, []byte("not a database, only text long enough to be junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, _ := HeaderSuspect(junk); !s {
		t.Error("a non-SQLite file is not suspect")
	}
}
