package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestCorruptIndexSetAsideAndRebuilt(t *testing.T) {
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
	// The page to damage is a live table's root, found rather than assumed:
	// a fixed page number may be a free page, which quick_check never reads,
	// once a migration changes the schema's layout (0045 did).
	var root, pageSize int
	if err := db.Writer().QueryRowContext(ctx,
		`SELECT rootpage FROM sqlite_master WHERE type = 'table' AND name = 'files'`).Scan(&root); err != nil {
		t.Fatal(err)
	}
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
		t.Fatal(err)
	}
	if root < 2 {
		t.Fatalf("files root page %d: want a page past the header", root)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Overwrite that page with junk so the header still reads.
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	start := (root - 1) * pageSize
	for i := start; i < len(b) && i < start+pageSize; i++ {
		b[i] = 0xAB
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	v, backup, err := CheckIndexFile(ctx, path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if v != IndexSetAside || backup == "" {
		t.Fatalf("verdict %v backup %q, want set aside", v, backup)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("damaged index still at its path: %v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	r := ReadRebuilding(dir)
	if r == nil || r.Backup != filepath.Base(backup) {
		t.Fatalf("rebuilding record %+v", r)
	}
	ClearRebuilding(dir)
	if ReadRebuilding(dir) != nil {
		t.Fatal("record not cleared")
	}
}

func TestCorruptIndexGarbageHeaderSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	if err := os.WriteFile(path, []byte("this is not a database at all, just text padding padding padding"), 0o600); err != nil {
		t.Fatal(err)
	}
	v, _, err := CheckIndexFile(context.Background(), path, time.Now())
	if err != nil || v != IndexSetAside {
		t.Fatalf("verdict %v err %v", v, err)
	}
}

func TestForeignIndexNotTouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE notes(id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes(body) VALUES('mine')`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	before, _ := os.ReadFile(path)
	v, backup, err := CheckIndexFile(context.Background(), path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if v == IndexSetAside || backup != "" {
		t.Fatalf("a foreign database was set aside: %v %q", v, backup)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("foreign database changed")
	}
	if ReadRebuilding(dir) != nil {
		t.Fatal("rebuilding record written for a foreign file")
	}
}
