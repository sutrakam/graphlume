package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
			if q, owed, _ := inc.reg.ResolveQueue(context.Background(), inc.runID); len(q) != 0 || owed.Any() {
				t.Errorf("queue %v owed %+v after the pass finished", q, owed)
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

// TestShouldYieldStopsBetweenSteps: a waiting writer makes a slicing pass stop
// after the step it is in, keeping its progress, as a spent budget does.
func TestShouldYieldStopsBetweenSteps(t *testing.T) {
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
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
		ShouldYield: func() bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining == 0 {
		t.Fatalf("stats = %+v: a waiter did not stop a four-file pass", stats)
	}
	stats, err = Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
	})
	if err != nil || stats.Remaining != 0 {
		t.Fatalf("second pass: %+v %v", stats, err)
	}
}

// TestSlicedPassRecordsTheFilesItHasNotApplied: between steps the run's
// pending set names exactly the changed files not yet applied; a pass that
// yields leaves the rest recorded; the pass that finishes clears it.
func TestSlicedPassRecordsTheFilesItHasNotApplied(t *testing.T) {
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
	pending := func() []string {
		got, err := h.reg.PendingChanges(ctx, h.runID)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, c := range got {
			paths = append(paths, c.Path)
		}
		sort.Strings(paths)
		return paths
	}
	var seen [][]string
	dir := t.TempDir()
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
		ShouldYield: func() bool {
			seen = append(seen, pending())
			return len(seen) == 2 // stop after the second step
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || len(seen[0]) != 3 || len(seen[1]) != 2 {
		t.Fatalf("pending between steps = %v, want 3 files then 2", seen)
	}
	if stats.Remaining != 2 {
		t.Fatalf("Remaining = %d, want 2", stats.Remaining)
	}
	if left := pending(); len(left) != 2 || left[0] != seen[1][0] || left[1] != seen[1][1] {
		t.Fatalf("after yielding, pending = %v, want %v", left, seen[1])
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
	}); err != nil {
		t.Fatal(err)
	}
	if left := pending(); len(left) != 0 {
		t.Fatalf("a finished pass left pending %v", left)
	}
}

// TestUnslicedPassClearsALeftoverPendingSet: a pass that fits one step goes
// through the unsliced branch, and it too leaves the pending set empty. Here
// a sliced pass yields with two files recorded, both are put back as they
// were indexed, and the next pass has nothing to apply: the files the set
// still names are no longer mid-update, so none may stay recorded.
func TestUnslicedPassClearsALeftoverPendingSet(t *testing.T) {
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
	steps := 0
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
		ShouldYield: func() bool { steps++; return steps == 2 },
	})
	if err != nil {
		t.Fatal(err)
	}
	left, err := h.reg.PendingChanges(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining != 2 || len(left) != 2 {
		t.Fatalf("Remaining = %d, pending = %v: want a pass that yields with 2 files left", stats.Remaining, left)
	}
	var revert []equivOp
	for _, c := range left {
		revert = append(revert, writeOp(c.Path, tree[c.Path]))
	}
	h.apply(revert)

	stats, err = Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining != 0 {
		t.Fatalf("Remaining = %d after a pass with nothing to apply", stats.Remaining)
	}
	if left, err := h.reg.PendingChanges(ctx, h.runID); err != nil || len(left) != 0 {
		t.Fatalf("pending = %v (%v) after the unsliced pass, want none", left, err)
	}
}

// A new subtree is applied in place: added files weigh a quarter of a changed
// one against the bulk threshold. Counted whole, 500 new files in a 1,800-file
// repository rebuilt the index and ran past two minutes.
func TestBulkWorkWeighsAddedFilesLess(t *testing.T) {
	var changes []FileChange
	for i := 0; i < 500; i++ {
		changes = append(changes, FileChange{Path: fmt.Sprintf("new/f%d.go", i), Kind: ChangeAdded})
	}
	for i := 0; i < 5; i++ {
		changes = append(changes, FileChange{Path: fmt.Sprintf("old/f%d.go", i), Kind: ChangeModified})
	}
	changes = append(changes, FileChange{Path: "old/gone.go", Kind: ChangeDeleted}, FileChange{Path: "old/same.go", Kind: ChangeSame})
	if got := countWork(changes); got != 506 {
		t.Fatalf("countWork = %d, want 506", got)
	}
	if got := bulkWork(changes); got != 131 {
		t.Errorf("bulkWork = %d, want 131 (500 added as 125, 6 changed)", got)
	}
	o := RefreshOptions{BulkMin: 300, BulkShare: 20}
	if bulkWork(changes) >= o.bulkThreshold(1800) {
		t.Error("a 500-file new subtree crosses the bulk threshold: it would rebuild")
	}
	var edits []FileChange
	for i := 0; i < 300; i++ {
		edits = append(edits, FileChange{Path: fmt.Sprintf("old/e%d.go", i), Kind: ChangeModified})
	}
	if bulkWork(edits) < o.bulkThreshold(1800) {
		t.Error("300 modified files stay under the bulk threshold: edits weigh one each")
	}
}
