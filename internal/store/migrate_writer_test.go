package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Migrate writes, so on a store with a separate writer it runs on the writer
// connection and never on the reader pool, even when handed the reader pool
// (db.DB), as callers do. Here every reader connection is held, so a
// migration that borrowed one would wait until the deadline.
func TestMigrateRunsOnTheWriter(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.SeparateWriter() {
		t.Fatal("an on-disk writable store has a separate writer")
	}
	db.SetMaxOpenConns(1)
	held, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := Migrate(tctx, db.DB, fixedClock()); err != nil {
		t.Fatalf("Migrate waited on the reader pool: %v", err)
	}
	if _, err := Migrate(tctx, db.Writer(), fixedClock()); err != nil {
		t.Fatalf("Migrate on the writer: %v", err)
	}
	_ = held.Close()
	if err := CheckVersion(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
}
