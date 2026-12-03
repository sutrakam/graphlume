package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSetWriterAutocheckpoint(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "a.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	read := func() int {
		var n int
		if err := db.Writer().QueryRowContext(ctx, `PRAGMA wal_autocheckpoint`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := db.SetWriterAutocheckpoint(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if n := read(); n != 0 {
		t.Fatalf("wal_autocheckpoint = %d, want 0", n)
	}
	if err := db.SetWriterAutocheckpoint(ctx, DefaultAutocheckpointPages); err != nil {
		t.Fatal(err)
	}
	if n := read(); n != DefaultAutocheckpointPages {
		t.Fatalf("wal_autocheckpoint = %d, want %d", n, DefaultAutocheckpointPages)
	}
	if _, err := CheckpointWAL(ctx, db); err != nil {
		t.Fatal(err)
	}
}
