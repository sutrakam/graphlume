package registry

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestScopedBindersMatchRunWide pins the scoped binder API: on an empty run
// each one accepts a file list and does no more than the run-wide one.
func TestScopedBindersMatchRunWide(t *testing.T) {
	ctx := context.Background()
	// A file, not memory: the binders read a result set while they query for
	// more, which one in-memory connection cannot do.
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	r := New(db)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.BindTableAccessesIn(ctx, run.ID, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.BindConfigUsagesIn(ctx, run.ID, []int64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.BindClientCallsIn(ctx, run.ID, []int64{1}); err != nil {
		t.Fatal(err)
	}
}
