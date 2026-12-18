package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func (h *harness) mutationSeq() int64 {
	h.t.Helper()
	seq, err := h.reg.MutationSeq(context.Background(), h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	return seq
}

// A pass that finds the working tree as the index has it leaves the run's
// mutation sequence where it was, so nothing keyed on it (the CSR, the
// context catalogue, the symbol index, an answer's etag) is loaded again.
// `index` on an up-to-date project moved it twice, and so did every pass of
// the watcher or the edit check that found nothing to do. A pass that
// changes the index still moves it, and the run's times are stamped either
// way.
func TestARefreshThatChangesNothingKeepsTheMutationSequence(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc One() { Two() }\n",
		"b.go": "package p\n\nfunc Two() {}\n",
	})
	h.resolveAll()
	opts := RefreshOptions{RunningAs: harnessBuild}

	// The first pass after the build settles whatever the build left to it.
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.ExecContext(ctx,
		`UPDATE index_runs SET started_unix = 1000, finished_unix = 1010 WHERE id = ?`, h.runID); err != nil {
		t.Fatal(err)
	}
	seq := h.mutationSeq()
	fp, err := h.reg.CatalogueFingerprint(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}

	for pass := 1; pass <= 3; pass++ {
		stats, err := Refresh(ctx, h.reg, h.runID, h.walker, opts)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Added+stats.Modified+stats.Deleted != 0 {
			t.Fatalf("pass %d changed files: %+v", pass, stats)
		}
		if got := h.mutationSeq(); got != seq {
			t.Fatalf("pass %d changed nothing and moved the mutation sequence from %d to %d", pass, seq, got)
		}
	}
	after, err := h.reg.CatalogueFingerprint(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if after != fp {
		t.Errorf("the run's fingerprint moved across passes that changed nothing: %+v, was %+v", after, fp)
	}
	run, err := h.reg.Run(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.StartedUnix <= 1000 || run.FinishedUnix <= 1010 {
		t.Errorf("the run's times were not stamped by a pass that changed nothing: started %d, finished %d", run.StartedUnix, run.FinishedUnix)
	}

	// Incremental called with nothing to apply, as a caller with its own
	// diff does.
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true}); err != nil {
		t.Fatal(err)
	}
	if got := h.mutationSeq(); got != seq {
		t.Errorf("an incremental pass over unchanged files moved the mutation sequence from %d to %d", seq, got)
	}

	// A pass that does change the index moves it.
	if err := os.WriteFile(filepath.Join(h.root, "b.go"), []byte("package p\n\nfunc Two() {}\n\nfunc Three() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, opts)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Modified != 1 {
		t.Fatalf("stats = %+v, want one modified file", stats)
	}
	if got := h.mutationSeq(); got <= seq {
		t.Errorf("a pass that re-indexed a file left the mutation sequence at %d", got)
	}
}
