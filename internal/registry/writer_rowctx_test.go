package registry

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The per-row inserts run under a context that cannot be cancelled. These tests
// pin what that must not change: the rows written, how cancellation stops a
// run, and how a failed row is undone.

func rowCount(t *testing.T, db *store.DB, table string, runID int64) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE index_run_id = ?`, runID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// manyFiles is content big enough to cross several batch boundaries.
func manyFiles(n int) ([]fileSpec, []edgeSpec) {
	var files []fileSpec
	var edges []edgeSpec
	for i := 0; i < n; i++ {
		fs := fileSpec{path: fmt.Sprintf("p/f%02d.go", i), lang: "go", hash: fmt.Sprintf("h%02d", i),
			content: fmt.Sprintf("package p\nfunc F%d() {}\n", i)}
		for j := 0; j < 3; j++ {
			fs.syms = append(fs.syms, symSpec{fqn: fmt.Sprintf("p.F%d_%d", i, j), name: fmt.Sprintf("F%d_%d", i, j), line: j * 4, kind: model.KindFunction})
		}
		files = append(files, fs)
		edges = append(edges, edgeSpec{srcFQN: fmt.Sprintf("p.F%d_0", i), dstFQN: fmt.Sprintf("p.F%d_1", i),
			kind: model.EdgeCalls, conf: model.ConfidenceHigh, source: model.SourceSourceCode, evFile: fs.path, evLine: 1})
	}
	return files, edges
}

// The oracle digest of a run does not depend on how its rows were batched:
// one transaction, many tiny ones, and a replay after an abandoned run all
// store the same content.
func TestWriterContentIsTheSameWhateverTheBatching(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	files, edges := manyFiles(20)

	digest := func(batch int) OracleResult {
		t.Helper()
		r.batchSize = batch
		run, err := r.BeginRun(ctx, "auto", "rev")
		if err != nil {
			t.Fatal(err)
		}
		writeContent(t, r, run.ID, files, edges)
		d, err := r.OracleDigest(ctx, run.ID, OracleOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.AbortRun(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
		return d
	}
	one, tiny, mid := digest(100_000), digest(1), digest(7)
	if d := one.Diff(tiny); len(d) != 0 {
		t.Fatalf("batch 1 differs from one transaction in sections %v", d)
	}
	if d := one.Diff(mid); len(d) != 0 {
		t.Fatalf("batch 7 differs from one transaction in sections %v", d)
	}
	if one.Rows["symbols"] != 60 || one.Rows["edges"] != 20 {
		t.Fatalf("oracle saw rows %v", one.Rows)
	}
}

// A run that died mid-batch is reclaimed and written again: the second run
// holds exactly what a run that never crashed holds.
func TestWriterReplayAfterAnAbandonedRunMatchesACleanRun(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	r.batchSize = 5
	files, edges := manyFiles(12)

	clean, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	writeContent(t, r, clean.ID, files, edges)
	want, err := r.OracleDigest(ctx, clean.ID, OracleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.AbortRun(ctx, clean.ID); err != nil {
		t.Fatal(err)
	}

	// The "crash": half the files are written, some batches are committed, and
	// the writer is dropped with a batch still open.
	dead, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, dead.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, fs := range files[:6] {
		if _, err := w.AddFile(ctx, &model.File{Path: fs.path, Language: "go", ContentHash: fs.hash}); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Close() // rolls back the open batch; the committed ones stay
	if rowCount(t, db, "files", dead.ID) == 0 {
		t.Fatal("the crash left no committed batch behind, so the test proves nothing")
	}
	ids, err := r.ReclaimAbandoned(ctx)
	if err != nil || len(ids) != 1 || ids[0] != dead.ID {
		t.Fatalf("reclaimed %v, err %v; want run %d", ids, err, dead.ID)
	}

	replay, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	writeContent(t, r, replay.ID, files, edges)
	got, err := r.OracleDigest(ctx, replay.ID, OracleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if d := want.Diff(got); len(d) != 0 {
		t.Fatalf("replay differs from a clean run in sections %v", d)
	}
}

// Cancelling mid-batch stops the run at the next row, with an error that is the
// cancellation, and the open batch is not kept.
func TestWriterCancelledMidBatchStopsAndDiscardsTheOpenBatch(t *testing.T) {
	bg := context.Background()
	r, db := newTestRegistry(t)
	r.batchSize = 4
	run, err := r.BeginRun(bg, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(bg, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()

	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	for i := 0; i < 6; i++ { // one full batch of 4 commits, 2 rows stay open
		if _, err := w.AddFile(ctx, &model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: "h"}); err != nil {
			t.Fatal(err)
		}
	}
	cancel()

	var cerr error
	for i := 6; i < 12 && cerr == nil; i++ {
		_, cerr = w.AddFile(ctx, &model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: "h"})
	}
	if !errors.Is(cerr, context.Canceled) {
		t.Fatalf("after cancel, AddFile returned %v; want an error wrapping context.Canceled", cerr)
	}
	if _, err := w.AddFile(bg, &model.File{Path: "late.go", Language: "go", ContentHash: "h"}); err == nil {
		t.Fatal("a writer that failed on cancellation accepted another row")
	}
	if err := w.Flush(bg); err == nil {
		t.Fatal("Flush after a cancelled batch reported success")
	}
	if n := rowCount(t, db, "files", run.ID); n != 4 {
		t.Fatalf("%d files kept; want only the 4 of the committed batch", n)
	}
}

// A context cancelled before the first row writes nothing and says why.
func TestWriterAlreadyCancelledWritesNothing(t *testing.T) {
	bg := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(bg, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(bg, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := w.AddFile(ctx, &model.File{Path: "a.go", Language: "go", ContentHash: "h"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("AddFile on a cancelled context returned %v", err)
	}
	if n := rowCount(t, db, "files", run.ID); n != 0 {
		t.Fatalf("%d files written under a cancelled context", n)
	}
}

// A writer that never received a row flushes, closes and leaves the run empty.
func TestWriterEmptyBatch(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("flush of an empty writer: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close of an empty writer: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	for _, tbl := range []string{"files", "symbols", "edges"} {
		if n := rowCount(t, db, tbl, run.ID); n != 0 {
			t.Fatalf("%d rows in %s of an empty run", n, tbl)
		}
	}
	if _, err := w.AddFile(ctx, &model.File{Path: "a.go", Language: "go", ContentHash: "h"}); err == nil {
		t.Fatal("a closed writer accepted a row")
	}
}

// A row the schema rejects fails its own file and nothing else: the file's
// rows are rolled back, and the batch carries on.
func TestWriterConstraintErrorRollsBackOnlyItsFile(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()

	if _, err := w.AddFile(ctx, &model.File{Path: "x.go", Language: "go", ContentHash: "h"}); err != nil {
		t.Fatal(err)
	}
	if err := w.BeginFile(ctx); err != nil {
		t.Fatal(err)
	}
	yid, err := w.AddFile(ctx, &model.File{Path: "y.go", Language: "go", ContentHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{Kind: model.KindFunction, Name: "Y", FQN: "p.Y", FileID: yid,
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
		t.Fatal(err)
	}
	// x.go is already in this run: UNIQUE(index_run_id, path).
	_, err = w.AddFile(ctx, &model.File{Path: "x.go", Language: "go", ContentHash: "h"})
	if err == nil {
		t.Fatal("a duplicate path was accepted")
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("a constraint error reported as a cancellation: %v", err)
	}
	if _, err := w.AddFile(ctx, &model.File{Path: "z.go", Language: "go", ContentHash: "h"}); err == nil {
		t.Fatal("a failed writer accepted a row before RollbackFile")
	}
	if err := w.RollbackFile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddFile(ctx, &model.File{Path: "z.go", Language: "go", ContentHash: "h"}); err != nil {
		t.Fatalf("writer unusable after RollbackFile: %v", err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := rowCount(t, db, "files", run.ID); n != 2 { // x.go and z.go, not y.go
		t.Fatalf("%d files; want x.go and z.go", n)
	}
	if n := rowCount(t, db, "symbols", run.ID); n != 0 {
		t.Fatalf("%d symbols of the rolled-back file survived", n)
	}
}

// Without a savepoint a rejected row dooms the batch: the error latches, Flush
// reports it, and nothing of the batch is committed.
func TestWriterConstraintErrorWithoutSavepointDoomsTheBatch(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	if _, err := w.AddFile(ctx, &model.File{Path: "x.go", Language: "go", ContentHash: "h"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddFile(ctx, &model.File{Path: "x.go", Language: "go", ContentHash: "h"}); err == nil {
		t.Fatal("a duplicate path was accepted")
	}
	if err := w.Flush(ctx); err == nil {
		t.Fatal("Flush hid the latched error")
	}
	_ = w.Close()
	if n := rowCount(t, db, "files", run.ID); n != 0 {
		t.Fatalf("%d files committed from a doomed batch", n)
	}
}
