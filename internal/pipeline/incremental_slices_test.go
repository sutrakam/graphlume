package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSlicedIncrementalEquivalence: applying a change one file at a time, with
// at most one unchanged file re-resolved per step and the rest carried in the
// backlog, converges to the same edges as a full index. This is the property
// that makes stopping between steps safe.
func TestSlicedIncrementalEquivalence(t *testing.T) {
	for _, tc := range equivalenceCases {
		t.Run(tc.name, func(t *testing.T) {
			full := newHarness(t, applyOps(tc.tree, tc.ops))
			full.resolveAll()
			want := full.edgeSet()

			inc := newHarness(t, tc.tree)
			inc.resolveAll()
			inc.apply(tc.ops)
			dir := t.TempDir()
			stats, err := Refresh(context.Background(), inc.reg, inc.runID, inc.walker, RefreshOptions{
				RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
			})
			if err != nil {
				t.Fatal(err)
			}
			if stats.Remaining != 0 {
				t.Fatalf("an unbounded sliced pass left %d files", stats.Remaining)
			}
			if _, err := os.Stat(filepath.Join(dir, backlogFile)); err == nil {
				t.Error("the backlog is still on disk after the pass finished")
			}
			diffEdges(t, "sliced incremental index", inc.edgeSet(), want)
		})
	}
}

// TestBudgetStopsBetweenStepsAndKeepsProgress: a pass that runs out of budget
// reports what is left, stamps nothing as finished, and the next pass
// completes the work.
func TestBudgetStopsBetweenStepsAndKeepsProgress(t *testing.T) {
	ctx := context.Background()
	tree := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d"} {
		tree[n+".go"] = "package p\n\nfunc " + n + "() {}\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.apply([]equivOp{
		writeOp("a.go", "package p\n\nfunc a() { b() }\n"),
		writeOp("b.go", "package p\n\nfunc b() { c() }\n"),
		writeOp("c.go", "package p\n\nfunc c() { d() }\n"),
		writeOp("d.go", "package p\n\nfunc d() {}\n\nfunc e() {}\n"),
	})
	dir := t.TempDir()
	// A budget no step can meet: one step runs, then the pass yields.
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir, Budget: time.Nanosecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining == 0 {
		t.Fatalf("stats = %+v: a nanosecond budget finished four files", stats)
	}
	// Nothing the first pass did is lost: the second finishes it.
	stats, err = Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining != 0 {
		t.Fatalf("second pass left %d", stats.Remaining)
	}
	full := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc a() { b() }\n",
		"b.go": "package p\n\nfunc b() { c() }\n",
		"c.go": "package p\n\nfunc c() { d() }\n",
		"d.go": "package p\n\nfunc d() {}\n\nfunc e() {}\n",
	})
	full.resolveAll()
	diffEdges(t, "two slices", h.edgeSet(), full.edgeSet())
}

// TestLargeChangeIsABulkChange: past the threshold Refresh says to rebuild
// and changes nothing.
func TestLargeChangeIsABulkChange(t *testing.T) {
	tree := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		tree[n+".go"] = "package p\n\nfunc " + n + "() {}\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.apply([]equivOp{
		writeOp("a.go", "package p\n\nfunc a() { b() }\n"),
		writeOp("b.go", "package p\n\nfunc b() { c() }\n"),
		writeOp("c.go", "package p\n\nfunc c() { d() }\n"),
	})
	_, err := Refresh(context.Background(), h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, BulkMin: 3,
	})
	var bulk *ErrBulkChange
	if !errors.As(err, &bulk) || bulk.Changed != 3 {
		t.Fatalf("err = %v, want a bulk change of 3 files", err)
	}
	// Two changed files are below the threshold.
	if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, BulkMin: 4,
	}); err != nil {
		t.Fatalf("below the threshold: %v", err)
	}
}

func TestBacklogRoundTrip(t *testing.T) {
	b := newResolveBacklog(t.TempDir())
	if p, owes := b.load(); len(p) != 0 || owes {
		t.Fatalf("a new backlog holds %v %v", p, owes)
	}
	if err := b.save([]string{"b.go", "a.go", "a.go"}, true); err != nil {
		t.Fatal(err)
	}
	p, owes := b.load()
	if len(p) != 2 || p[0] != "a.go" || p[1] != "b.go" || !owes {
		t.Errorf("load = %v %v, want [a.go b.go] true", p, owes)
	}
	if err := b.save(nil, false); err != nil {
		t.Fatal(err)
	}
	if p, owes := b.load(); len(p) != 0 || owes {
		t.Errorf("an emptied backlog holds %v %v", p, owes)
	}
	var none *resolveBacklog
	if err := none.save([]string{"x"}, true); err != nil || none.size() != 0 {
		t.Error("a nil backlog must be a no-op")
	}
}

func TestBulkThreshold(t *testing.T) {
	o := RefreshOptions{BulkMin: 300, BulkShare: 50}
	if got := o.bulkThreshold(1000); got != 300 {
		t.Errorf("1000 files: %d, want 300", got)
	}
	if got := o.bulkThreshold(33000); got != 660 {
		t.Errorf("33000 files: %d, want 660", got)
	}
	if got := (RefreshOptions{}).bulkThreshold(33000); got != 0 {
		t.Errorf("off: %d, want 0", got)
	}
}
