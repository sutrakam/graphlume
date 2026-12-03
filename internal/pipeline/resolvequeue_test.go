package pipeline

import (
	"context"
	"testing"
	"time"
)

func (h *harness) filesWithPendingRefs() int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT count(DISTINCT sr.file_id) FROM symbol_references sr JOIN files f ON f.id = sr.file_id
		 WHERE f.index_run_id = ? AND sr.resolution = 'pending'`, h.runID).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// TestCapBoundsWork: with a cap of one file per step, one step resolves one
// file. Before the allowlist, Resolve bound every pending reference in the
// run, so the cap limited the resets and nothing else.
func TestCapBoundsWork(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"d.go": "package p\n\nfunc D() {}\n",
		"a.go": "package p\n\nfunc A() { D() }\n",
		"b.go": "package p\n\nfunc B() { D() }\n",
		"c.go": "package p\n\nfunc C() { D() }\n",
	})
	h.resolveAll()
	// Deleting d.go makes the three callers' references pending.
	h.remove("d.go")
	dir := t.TempDir()
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir, Budget: time.Nanosecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	// One step in Incremental and one in the drain (a drain always runs one
	// step), one file each: one of the three callers is still pending.
	if got := h.filesWithPendingRefs(); got != 1 {
		t.Fatalf("%d files still hold pending references, want 1 (stats %+v)", got, stats)
	}
	if stats.Remaining != 1 {
		t.Errorf("Remaining = %d, want 1", stats.Remaining)
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
	}); err != nil {
		t.Fatal(err)
	}
	if got := h.filesWithPendingRefs(); got != 0 {
		t.Fatalf("after the second pass %d files are pending", got)
	}
	full := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { D() }\n",
		"b.go": "package p\n\nfunc B() { D() }\n",
		"c.go": "package p\n\nfunc C() { D() }\n",
	})
	full.resolveAll()
	diffEdges(t, "capped passes", h.edgeSet(), full.edgeSet())
}
