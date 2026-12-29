package pipeline

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// atomicFixture is four indexed files, each then edited to add a second
// function (a2, b2, c2, d2), so a reader can count how many of the edits it
// sees.
func atomicFixture(t *testing.T) *harness {
	t.Helper()
	tree := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d"} {
		tree[n+".go"] = "package p\n\nfunc " + n + "() {}\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.apply([]equivOp{
		writeOp("a.go", "package p\n\nfunc a() { b() }\n\nfunc a2() {}\n"),
		writeOp("b.go", "package p\n\nfunc b() { c() }\n\nfunc b2() {}\n"),
		writeOp("c.go", "package p\n\nfunc c() { d() }\n\nfunc c2() {}\n"),
		writeOp("d.go", "package p\n\nfunc d() {}\n\nfunc d2() {}\n"),
	})
	return h
}

// otherProcess opens the index file a second time, as the MCP server or a
// hook in another process does.
func otherProcess(t *testing.T, h *harness, readOnly bool) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), store.Options{Path: h.db.Path(), ReadOnly: readOnly})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// editsSeen is how many of atomicFixture's added functions db sees.
func editsSeen(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM symbols WHERE name IN ('a2', 'b2', 'c2', 'd2')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func lockHeld() bool { return true }

// TestIncrementalPublishAtomic: a pass that fits the atomic limits is one
// write transaction. A reader in another process, looking between every step
// of it, sees the index as it was before the pass; after the pass, as it is
// after. Never a mix.
func TestIncrementalPublishAtomic(t *testing.T) {
	ctx := context.Background()
	h := atomicFixture(t)
	reader := otherProcess(t, h, true)
	var mid []int
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: t.TempDir(),
		Atomic: AtomicPass{Files: 200, Budget: time.Minute, LockHeld: lockHeld,
			stepped: func() { mid = append(mid, editsSeen(t, reader)) }},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining != 0 {
		t.Fatalf("Remaining = %d, want 0", stats.Remaining)
	}
	if len(mid) != 4 {
		t.Fatalf("steps seen = %d, want 4 (Batch 1, four files)", len(mid))
	}
	for i, n := range mid {
		if n != 0 {
			t.Fatalf("after step %d a reader saw %d of 4 edits: a mix of old and new", i+1, n)
		}
	}
	if n := editsSeen(t, reader); n != 4 {
		t.Fatalf("after the pass a reader sees %d of 4 edits, want 4", n)
	}
	if n, err := h.reg.PendingChangeCount(ctx, h.runID); err != nil || n != 0 {
		t.Fatalf("pending after the pass = %d (%v), want 0", n, err)
	}
}

// TestLargePassReportsUpdating: a pass over the file limit keeps today's
// slices; between them the run reports "index updating: N of M files", and
// the report is gone when the pass ends.
func TestLargePassReportsUpdating(t *testing.T) {
	ctx := context.Background()
	h := atomicFixture(t)
	var seen []string
	_, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: t.TempDir(),
		Atomic: AtomicPass{Files: 2, Budget: time.Minute, LockHeld: lockHeld,
			stepped: func() { t.Error("a pass over the file limit ran as one transaction") }},
		ShouldYield: func() bool {
			p, err := h.reg.PendingProgress(ctx, h.runID)
			if err != nil {
				t.Fatal(err)
			}
			// ShouldYield is asked by the resolve drain after the slices
			// too, when nothing is part way any more.
			if s := p.String(); s != "" {
				seen = append(seen, s)
			}
			return false
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"index updating: 1 of 4 files", "index updating: 2 of 4 files", "index updating: 3 of 4 files"}
	if len(seen) != len(want) {
		t.Fatalf("progress between steps = %q, want %q", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("progress between steps = %q, want %q", seen, want)
		}
	}
	p, err := h.reg.PendingProgress(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if s := p.String(); s != "" {
		t.Fatalf("after the pass the run still reports %q", s)
	}
}

// TestAtomicPassFinishesWhatIsNearlyDone: a pass over its time stops only when
// the files left would take that long again.
func TestAtomicPassFinishesWhatIsNearlyDone(t *testing.T) {
	a := AtomicPass{Files: 200, Budget: 2 * time.Second}
	for _, tc := range []struct {
		elapsed time.Duration
		written int
		want    bool
	}{
		{4 * time.Second, 1, false},
		{5 * time.Second, 40, true},
		{5 * time.Second, 60, false},
		{9 * time.Second, 60, true},
		{9 * time.Second, 94, false},
	} {
		if got := a.overran(tc.elapsed, tc.written, 100); got != tc.want {
			t.Errorf("overran(%s, %d of 100) = %v, want %v", tc.elapsed, tc.written, got, tc.want)
		}
	}
}

// TestAtomicPassOverrunFallsBackToSlices: a pass whose transaction runs past
// twice its budget commits what it has applied and goes on in today's
// yielding slices; a writer in another process waiting on the index gets in
// within its busy timeout.
func TestAtomicPassOverrunFallsBackToSlices(t *testing.T) {
	ctx := context.Background()
	h := atomicFixture(t)
	reader := otherProcess(t, h, true)
	hook := otherProcess(t, h, false)
	clock := time.Unix(1_000_000, 0)
	var hookErr error
	var hookTook time.Duration
	var wg sync.WaitGroup
	steps := 0
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: t.TempDir(),
		Atomic: AtomicPass{Files: 200, Budget: time.Second, LockHeld: lockHeld,
			now: func() time.Time { return clock },
			stepped: func() {
				steps++
				if steps == 1 {
					// The first step took three seconds by the pass's clock,
					// past twice the budget.
					clock = clock.Add(3 * time.Second)
					wg.Add(1)
					go func() {
						defer wg.Done()
						began := time.Now()
						tx, err := hook.BeginWrite(ctx)
						if err == nil {
							_, err = tx.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq WHERE id = ?`, h.runID)
							if err == nil {
								err = tx.Commit()
							} else {
								_ = tx.Rollback()
							}
						}
						hookErr, hookTook = err, time.Since(began)
					}()
				}
			}},
		// The slices that take over yield at once.
		ShouldYield: func() bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if steps != 1 {
		t.Fatalf("steps inside the transaction = %d, want 1 (it overran after the first)", steps)
	}
	if stats.Remaining != 3 {
		t.Fatalf("Remaining = %d, want 3: the overrun pass commits one file and yields", stats.Remaining)
	}
	if n := editsSeen(t, reader); n != 1 {
		t.Fatalf("after the overrun a reader sees %d edits, want the 1 committed", n)
	}
	if n, err := h.reg.PendingChangeCount(ctx, h.runID); err != nil || n != 3 {
		t.Fatalf("pending after the overrun = %d (%v), want 3", n, err)
	}
	if p, err := h.reg.PendingProgress(ctx, h.runID); err != nil || p.String() != "index updating: 1 of 4 files" {
		t.Fatalf("progress after the overrun = %q (%v), want the pass's own total kept", p.String(), err)
	}
	if hookErr != nil {
		t.Fatalf("a writer waiting during the pass failed: %v", hookErr)
	}
	if hookTook >= 10*time.Second {
		t.Fatalf("a writer waited %s, past the busy timeout", hookTook)
	}
}

// TestAtomicPassLockOrder: the transaction begins (BEGIN IMMEDIATE) only
// after the index lock is held, and never without it; a write from another
// process and one from another goroutine of this process, both started while
// the transaction is open, complete once it commits.
func TestAtomicPassLockOrder(t *testing.T) {
	ctx := context.Background()

	t.Run("lock then begin", func(t *testing.T) {
		h := atomicFixture(t)
		hook := otherProcess(t, h, false)
		var order []string
		var wg sync.WaitGroup
		errs := make([]error, 2)
		started := false
		_, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
			RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: t.TempDir(),
			Atomic: AtomicPass{Files: 200, Budget: time.Minute,
				LockHeld: func() bool { order = append(order, "lock"); return true },
				began:    func() { order = append(order, "begin") },
				stepped: func() {
					if started {
						return
					}
					started = true
					wg.Add(2)
					go func() { // a hook in another process
						defer wg.Done()
						errs[0] = touchRun(ctx, hook, h.runID)
					}()
					go func() { // another writer in this process
						defer wg.Done()
						errs[1] = touchRun(context.Background(), h.db, h.runID)
					}()
				}},
		})
		if err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if len(order) < 2 || order[0] != "lock" || order[1] != "begin" {
			t.Fatalf("order = %q, want the index lock before BEGIN IMMEDIATE", order)
		}
		for i, err := range errs {
			if err != nil {
				t.Fatalf("concurrent write %d failed: %v", i, err)
			}
		}
	})

	t.Run("no lock no transaction", func(t *testing.T) {
		h := atomicFixture(t)
		reader := otherProcess(t, h, true)
		var mid []int
		_, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
			RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: t.TempDir(),
			Atomic: AtomicPass{Files: 200, Budget: time.Minute,
				LockHeld: func() bool { return false },
				began:    func() { t.Error("BEGIN IMMEDIATE without the index lock") }},
			ShouldYield: func() bool { mid = append(mid, editsSeen(t, reader)); return false },
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(mid) == 0 || mid[0] == 0 {
			t.Fatalf("between slices a reader saw %v: want the sliced pass, which commits each step", mid)
		}
	})
}

// touchRun is a small write transaction on the run's row.
func touchRun(ctx context.Context, db *store.DB, runID int64) error {
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq WHERE id = ?`, runID); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// TestAtomicPassStepsWithoutBatch: with no batch size (the edit refresher,
// plain index) an atomic pass still counts steps of atomicStepFiles.
func TestAtomicPassStepsWithoutBatch(t *testing.T) {
	defer func(n int) { atomicStepFiles = n }(atomicStepFiles)
	atomicStepFiles = 2
	ctx := context.Background()
	h := atomicFixture(t)
	steps := 0
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 0, ResolveCap: 1, BacklogDir: t.TempDir(),
		Atomic: AtomicPass{Files: 200, Budget: time.Minute, LockHeld: lockHeld,
			stepped: func() { steps++ }},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining != 0 {
		t.Fatalf("Remaining = %d, want 0", stats.Remaining)
	}
	if steps != 2 {
		t.Fatalf("steps = %d, want 2: four files in steps of two", steps)
	}
}
