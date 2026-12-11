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
// migration that borrowed one would wait on the pool: the pool's wait count
// says so directly, and the deadline is only a backstop that ends such a wait.
// It is generous because the migrations themselves take seconds under -race.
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

	waits := db.Stats().WaitCount
	tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if _, err := Migrate(tctx, db.DB, fixedClock()); err != nil {
		t.Fatalf("Migrate waited on the reader pool: %v", err)
	}
	if _, err := Migrate(tctx, db.Writer(), fixedClock()); err != nil {
		t.Fatalf("Migrate on the writer: %v", err)
	}
	if n := db.Stats().WaitCount - waits; n != 0 {
		t.Fatalf("Migrate waited %d times for a reader connection", n)
	}
	_ = held.Close()
	if err := CheckVersion(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
}
