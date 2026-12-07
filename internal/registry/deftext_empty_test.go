package registry

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// A run with no functions or methods has no definition text to backfill.
// Every refresh asks, so the answer must come without a write transaction:
// here another connection holds the write lock, and a backfill that began
// one would wait for it.
func TestBackfillOfARunWithNoDefinitionsTakesNoWriteLock(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	other, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	tx, err := other.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()

	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n, err := reg.BackfillDefinitionText(tctx, run.ID)
	if err != nil {
		t.Fatalf("backfill of an empty run waited for the write lock: %v", err)
	}
	if n != 0 {
		t.Errorf("backfilled %d definitions in an empty run", n)
	}
}
