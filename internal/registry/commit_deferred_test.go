package registry

import (
	"context"
	"errors"
	"testing"
)

// Publishing a run while its bulk-load indexes and triggers are dropped would
// serve queries with no index and run stats that no trigger keeps honest.
func TestCommitRunRefusesWithDeferredSchema(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	err = r.CommitRun(ctx, run.ID)
	if !errors.Is(err, ErrDeferredSchema) {
		t.Fatalf("CommitRun with deferred objects: %v, want ErrDeferredSchema", err)
	}
	if n := mustCount(t, db, `SELECT committed FROM index_runs WHERE id = ?`, run.ID); n != 0 {
		t.Fatal("the run was published")
	}
	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatalf("CommitRun after RestoreDeferred: %v", err)
	}
}
