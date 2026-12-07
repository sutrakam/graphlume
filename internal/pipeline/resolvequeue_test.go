package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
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

func TestOrderFirst(t *testing.T) {
	got := orderFirst([]int64{1, 2, 3, 4, 5, 6}, []int64{5, 9}, []int64{3, 5}, []int64{6})
	if want := []int64{5, 3, 6, 1, 2, 4}; !reflect.DeepEqual(got, want) {
		t.Errorf("orderFirst = %v, want %v", got, want)
	}
}

// TestQueueIsInTheIndex: what a capped step leaves is in the index, not in a
// file beside it, and the next pass finishes it.
func TestQueueIsInTheIndex(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"d.go": "package p\n\nfunc D() {}\n",
		"a.go": "package p\n\nfunc A() { D() }\n",
		"b.go": "package p\n\nfunc B() { D() }\n",
		"c.go": "package p\n\nfunc C() { D() }\n",
	})
	h.resolveAll()
	h.remove("d.go")
	dir := t.TempDir()
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir, Budget: time.Nanosecond,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, backlogFile)); err == nil {
		t.Error("a resolve.backlog file was written; the queue belongs in the index")
	}
	queued, _, err := h.reg.ResolveQueue(ctx, h.runID)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queue = %v (%v), want one file", queued, err)
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if queued, _, _ = h.reg.ResolveQueue(ctx, h.runID); len(queued) != 0 {
		t.Errorf("queue after the second pass = %v", queued)
	}
}

// TestLegacyBacklogFileIsImported: a resolve.backlog written by the file
// version is taken into the queue once and removed.
func TestLegacyBacklogFileIsImported(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, backlogFile), []byte("!gotypes\na.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newResolveBacklog(h.reg, h.runID, dir)
	paths, owed, err := b.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, []string{"a.go"}) || !owed.GoTypes {
		t.Errorf("load = %v %+v, want [a.go] with go types owed", paths, owed)
	}
	if _, err := os.Stat(filepath.Join(dir, backlogFile)); err == nil {
		t.Error("the legacy file is still there")
	}
}

// TestUncappedPassLeavesTheQueue: a pass with no cap that leaves the queue
// (the edit refresher's synchronous check) does not take a queue another
// writer left.
func TestUncappedPassLeavesTheQueue(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() {}\n",
		"b.go": "package p\n\nfunc B() {}\n",
	})
	h.resolveAll()
	if err := h.reg.ReplaceResolveQueue(ctx, h.runID, []string{"b.go"}, registry.ResolveOwed{}); err != nil {
		t.Fatal(err)
	}
	h.write("a.go", "package p\n\nfunc A() { B() }\n")
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, LeaveResolveQueue: true}); err != nil {
		t.Fatal(err)
	}
	queued, _, err := h.reg.ResolveQueue(ctx, h.runID)
	if err != nil || !reflect.DeepEqual(queued, []string{"b.go"}) {
		t.Errorf("queue = %v (%v), want [b.go] untouched", queued, err)
	}
}

// TestAChangeReplacedButNeverReResolvedIsRecovered: b.go calls C, which no
// file defines. a.go gains C. The pass that replaced a.go dies before
// re-resolving (Resolve: false stands in for the crash). The next pass sees no
// changed file on disk, so only the recorded change can select b.go.
func TestAChangeReplacedButNeverReResolvedIsRecovered(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() {}\n",
		"b.go": "package p\n\nfunc B() { C() }\n",
	})
	h.resolveAll()
	h.write("a.go", "package p\n\nfunc A() {}\n\nfunc C() {}\n")
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild}); err != nil {
		t.Fatal(err)
	}
	full := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() {}\n\nfunc C() {}\n",
		"b.go": "package p\n\nfunc B() { C() }\n",
	})
	full.resolveAll()
	diffEdges(t, "recovered pass", h.edgeSet(), full.edgeSet())
	if ch, _ := h.reg.QueuedChanges(ctx, h.runID); len(ch) != 0 {
		t.Errorf("changed rows left after recovery: %+v", ch)
	}
}

// TestBindersRunOncePerPass: a pass of four capped steps binds client calls
// once, at the end, not once per step.
func TestBindersRunOncePerPass(t *testing.T) {
	ctx := context.Background()
	tree := map[string]string{"d.go": "package p\n\nfunc D() {}\n"}
	for _, n := range []string{"a", "b", "c", "e"} {
		tree[n+".go"] = "package p\n\nfunc " + strings.ToUpper(n) + "() { D() }\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.remove("d.go")
	var runs atomic.Int32
	runWideHook = func() { runs.Add(1) }
	t.Cleanup(func() { runWideHook = nil })
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("run-wide binders ran %d times in one pass, want 1", got)
	}
}
