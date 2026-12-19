package registry

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/pkg/model"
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

// publishChanges publishes a revision of 20 files over one of old files and
// returns the rows the publishing call changed.
func publishChanges(t *testing.T, old int, opts ...CommitOption) int64 {
	t.Helper()
	ctx := context.Background()
	r, db := newDiskRegistry(t)
	publishFiles(t, r, old, "alpha")
	run, err := r.BeginRun(ctx, "auto", "beta")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		f := model.File{Path: fmt.Sprintf("f%03d.go", i), Language: "go", ContentHash: "beta" + fmt.Sprint(i)}
		if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithContent("package p // beta")); err != nil {
			t.Fatal(err)
		}
	}
	before, ok := db.WriteCount(ctx)
	if !ok {
		t.Fatal("the store cannot count its writes")
	}
	if err := r.CommitRun(ctx, run.ID, opts...); err != nil {
		t.Fatal(err)
	}
	after, _ := db.WriteCount(ctx)
	return after - before
}

// TestFlipPublishDoesNotGrowWithTheRevisionItReplaces: what the publishing
// call writes under a flip is the same whether the revision it replaces has
// 30 files or 300, where the atomic publish writes that revision's every row
// (and holds the write lock while it does).
func TestFlipPublishDoesNotGrowWithTheRevisionItReplaces(t *testing.T) {
	small, large := publishChanges(t, 30, WithPublishFlip()), publishChanges(t, 300, WithPublishFlip())
	if small != large {
		t.Errorf("a flip publish changed %d rows over a revision of 30 files and %d over one of 300", small, large)
	}
	atomicSmall, atomicLarge := publishChanges(t, 30), publishChanges(t, 300)
	if atomicLarge < atomicSmall+270 {
		t.Errorf("an atomic publish changed %d rows over 30 files and %d over 300: it no longer measures the replaced revision", atomicSmall, atomicLarge)
	}
	if large >= atomicSmall {
		t.Errorf("a flip publish over 300 files changed %d rows, an atomic one over 30 files %d", large, atomicSmall)
	}
}

// The size of a reclaim transaction follows how long the last one took: an
// overrun is scaled down to the target and at least halved, a quick one is
// doubled, and neither bound is passed.
func TestNextReclaimFiles(t *testing.T) {
	for _, tc := range []struct {
		n    int
		took time.Duration
		want int
	}{
		{16, reclaimTarget / 2, 16},
		{16, reclaimTarget / 5, 32},
		{reclaimMaxFiles, time.Millisecond, reclaimMaxFiles},
		{256, 2 * reclaimTarget, 128},
		{256, 16 * reclaimTarget, 16},
		{256, reclaimTarget + reclaimTarget/10, 128},
		{1, time.Minute, 1},
		{2, time.Minute, 1},
	} {
		if got := nextReclaimFiles(tc.n, tc.took); got != tc.want {
			t.Errorf("after %d files in %v the next chunk is %d files, want %d", tc.n, tc.took, got, tc.want)
		}
	}
}

// A reclaim starts small and keeps its size from one call to the next. Each
// call began again at 256 files, so a caller that reclaims a second at a
// time never ran a chunk that had been sized by the one before it.
func TestReclaimKeepsItsChunkSizeAcrossCalls(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	old := publishFiles(t, r, 300, "alpha")
	publishFiles(t, r, 300, "beta", WithPublishFlip())

	if _, err := r.ReclaimRetired(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files WHERE index_run_id = ?`, old); n != 300-reclaimStartFiles {
		t.Fatalf("the first chunk left %d files of 300, want %d: it is %d files", n, 300-reclaimStartFiles, reclaimStartFiles)
	}
	size := r.reclaimFiles.Load()
	if size <= 0 {
		t.Fatal("the first chunk did not size the next")
	}
	// The next call's first chunk is the size the last one settled on.
	r.reclaimFiles.Store(7)
	if _, err := r.ReclaimRetired(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files WHERE index_run_id = ?`, old); n != 300-reclaimStartFiles-7 {
		t.Errorf("the second call left %d files, want %d: its chunk was not the size carried over", n, 300-reclaimStartFiles-7)
	}
}
