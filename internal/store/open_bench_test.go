package store

import (
	"context"
	"path/filepath"
	"testing"
)

// migratedFile creates a migrated on-disk index and returns its path.
func migratedFile(tb testing.TB) string {
	tb.Helper()
	ctx := context.Background()
	path := filepath.Join(tb.TempDir(), "index.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		_ = db.Close()
		tb.Fatal(err)
	}
	if err := db.Close(); err != nil {
		tb.Fatal(err)
	}
	return path
}

// BenchmarkOpen is what every command pays to open its index.
func BenchmarkOpen(b *testing.B) {
	ctx := context.Background()
	path := migratedFile(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		db, err := Open(ctx, Options{Path: path})
		if err != nil {
			b.Fatal(err)
		}
		if err := db.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

// Opening a store opens the connections it needs to check the file, not the
// whole reader pool: each connection loads the schema, and a command that
// runs one query should not pay for eight. The pragma guarantee does not
// depend on it, because every connection is checked when it is created.
func TestOpenDoesNotFillReaderPool(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: migratedFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := db.Stats().OpenConnections; got > 1 {
		t.Errorf("reader pool holds %d connections after Open, want at most 1", got)
	}
}
