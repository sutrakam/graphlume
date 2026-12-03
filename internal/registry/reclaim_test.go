package registry

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func publishFiles(t *testing.T, r *Registry, n int, word string, opts ...CommitOption) int64 {
	t.Helper()
	ctx := context.Background()
	run, err := r.BeginRun(ctx, "auto", word)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		f := model.File{Path: fmt.Sprintf("f%03d.go", i), Language: "go", ContentHash: word + fmt.Sprint(i)}
		if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithContent("package p // "+word)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.CommitRun(ctx, run.ID, opts...); err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func TestFlipLeavesTheOldRunForReclaim(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	old := publishFiles(t, r, 300, "alpha")
	cur := publishFiles(t, r, 300, "beta", WithPublishFlip())

	if n := mustCount(t, db, `SELECT count(*) FROM files WHERE index_run_id = ?`, old); n != 300 {
		t.Fatalf("flip deleted the old run's rows (%d files left)", n)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM index_runs WHERE committed = 1`); n != 1 {
		t.Fatalf("%d committed runs", n)
	}
	if n := mustCount(t, db, `SELECT id FROM index_runs WHERE committed = 1`); n != cur {
		t.Fatalf("committed run %d, want %d", n, cur)
	}

	done, err := r.ReclaimRetired(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done {
		t.Fatal("a zero budget reclaimed 300 files in one chunk")
	}
	for !done {
		if done, err = r.ReclaimRetired(ctx, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if n := mustCount(t, db, `SELECT count(*) FROM index_runs WHERE id = ?`, old); n != 0 {
		t.Fatal("the retired run survived reclaim")
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files_fts WHERE files_fts MATCH 'alpha'`); n != 0 {
		t.Fatalf("%d search rows of the retired run survived", n)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files_fts WHERE files_fts MATCH 'beta'`); n != 300 {
		t.Fatalf("search rows of the current run: %d, want 300", n)
	}
}

// A reclaim never touches the run being written or the published one.
func TestReclaimRetiredLeavesIndexingAndPublishedRuns(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	cur := publishFiles(t, r, 3, "alpha")
	staging, err := r.BeginRun(ctx, "auto", "next")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "x.go", Language: "go", ContentHash: "x"}
	if err := r.ReplaceFile(ctx, staging.ID, &f, nil, nil, WithContent("package p")); err != nil {
		t.Fatal(err)
	}
	if done, err := r.ReclaimRetired(ctx, time.Second); err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files WHERE index_run_id IN (?, ?)`, cur, staging.ID); n != 4 {
		t.Fatalf("%d files left, want 4", n)
	}
}

func TestFlipGivesTheSameDigestAsAtomic(t *testing.T) {
	ra, _ := newTestRegistry(t)
	rb, _ := newTestRegistry(t)
	publishFiles(t, ra, 20, "alpha")
	publishFiles(t, rb, 20, "alpha")
	a := publishFiles(t, ra, 20, "beta")
	b := publishFiles(t, rb, 20, "beta", WithPublishFlip())
	ctx := context.Background()
	da, err := ra.RegistryDigest(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	db, err := rb.RegistryDigest(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if da != db {
		t.Fatalf("digest differs: atomic %s, flip %s", da, db)
	}
}

func TestReclaimAbandonedIsChunked(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "x")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		f := model.File{Path: fmt.Sprintf("f%03d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithContent("package p")); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := r.ReclaimAbandoned(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != run.ID {
		t.Fatalf("reclaimed %v", ids)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files`); n != 0 {
		t.Fatalf("%d files left", n)
	}
}
