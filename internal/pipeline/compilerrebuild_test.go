package pipeline

import (
	"context"
	"testing"
)

// rebuilt indexes the harness's tree again from nothing, as a full rebuild
// does, and binds it.
func (h *harness) rebuilt() {
	h.t.Helper()
	ctx := context.Background()
	run, err := h.reg.BeginRun(ctx, "fast", "")
	if err != nil {
		h.t.Fatal(err)
	}
	w, err := h.reg.NewWriter(ctx, run.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	sink := NewRegistrySink(w)
	if _, err := NewRunner(h.walker, Options{}).Run(ctx, sink); err != nil {
		h.t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		h.t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		h.t.Fatal(err)
	}
	h.runID = run.ID
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		h.t.Fatal(err)
	}
}

// covered counts the files a compiler index is on record for.
func (h *harness) covered() int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM compiler_coverage WHERE index_run_id = ?`, h.runID).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// TestRebuildKeepsProof: a rebuild starts from no edges, and the index the
// compiler left still describes every file. No indexer runs.
func TestRebuildKeepsProof(t *testing.T) {
	h, _ := restoreRepo(t)
	want := h.covered()
	h.rebuilt()
	if n := h.exactFrom("caller"); n != 0 {
		t.Fatalf("%d exact edges from caller straight after a rebuild; this proves nothing", n)
	}
	r := RestoreRebuiltProof(context.Background(), h.reg, h.runID, h.root)
	if r.Err != nil || r.Projects != 1 || r.Restored != 1 {
		t.Fatalf("restore = %+v, want one project read and one edge", r)
	}
	if n := h.exactFrom("caller"); n != 1 {
		t.Errorf("%d exact edges from caller, want 1", n)
	}
	if n := h.covered(); n != want || n == 0 {
		t.Errorf("%d files on record as compiler-indexed, want %d", n, want)
	}
}

// TestRebuildLowersProofOfAnEditedTarget: the file called was edited since the
// compiler read it, so the call is the compiler's but not exact, and the file
// is not on record as read.
func TestRebuildLowersProofOfAnEditedTarget(t *testing.T) {
	h, _ := restoreRepo(t)
	want := h.covered() - 1
	h.write("src/other.rs", "pub fn target() {\n    let _ = 1;\n}\n")
	h.rebuilt()
	if r := RestoreRebuiltProof(context.Background(), h.reg, h.runID, h.root); r.Err != nil {
		t.Fatal(r.Err)
	}
	if n := h.exactFrom("caller"); n != 0 {
		t.Errorf("%d exact edges into the edited file, want 0", n)
	}
	if n, _ := h.pendingFrom("caller"); n != 1 {
		t.Errorf("%d lowered edges from caller, want 1", n)
	}
	if n := h.covered(); n != want {
		t.Errorf("%d files on record as compiler-indexed, want %d", n, want)
	}
}

// TestRebuildTakesNothingFromAnEditedCaller: the lines of an edited file are
// not the ones the compiler read.
func TestRebuildTakesNothingFromAnEditedCaller(t *testing.T) {
	h, _ := restoreRepo(t)
	h.write("src/lib.rs", "pub mod other;\n\npub fn caller() {\n    other::target();\n}\n")
	h.rebuilt()
	if r := RestoreRebuiltProof(context.Background(), h.reg, h.runID, h.root); r.Err != nil {
		t.Fatal(r.Err)
	}
	exact := h.exactFrom("caller")
	lowered, _ := h.pendingFrom("caller")
	if exact != 0 || lowered != 0 {
		t.Errorf("%d exact and %d lowered compiler edges from the edited caller, want none", exact, lowered)
	}
}
