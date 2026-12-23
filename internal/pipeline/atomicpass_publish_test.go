package pipeline

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// graphSeen is what one statement, so one snapshot, of db sees: how many of
// the functions the edit adds, and how many edges the compiler proved.
func graphSeen(t *testing.T, db *store.DB) string {
	t.Helper()
	var added, exact int
	if err := db.QueryRowContext(context.Background(), `
		SELECT (SELECT COUNT(*) FROM symbols WHERE name LIKE 'Added%'),
		       (SELECT COUNT(*) FROM edges_v WHERE confidence = 'exact')`).Scan(&added, &exact); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%d added, %d exact", added, exact)
}

// TestMultiFileGoUpdatePublishesOnce: an update of more Go files than one
// step of an atomic pass holds is published once, after its type check. A
// reader in another process sees the graph as it was or as it is after, never
// the first step's files beside the rest's old ones.
//
// The pass once resolved and type-checked after every step. The check covers
// the whole module and takes seconds on a real one, so the first step alone
// ran past twice the pass's budget, and the pass published that step and
// applied the rest in slices: the limit that makes a pass atomic was spent by
// the pass's own bookkeeping. Here the check is made to take five seconds by
// the pass's clock.
func TestMultiFileGoUpdatePublishesOnce(t *testing.T) {
	const files = 30 // one step is atomicStepFiles (24)
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			tree := map[string]string{"go.mod": "module example.com/p\n\ngo 1.22\n"}
			body := func(i int) string {
				if i == files-1 {
					return fmt.Sprintf("package p\n\nfunc F%02d() int { return 0 }\n", i)
				}
				return fmt.Sprintf("package p\n\nfunc F%02d() int { return F%02d() }\n", i, i+1)
			}
			for i := range files {
				tree[fmt.Sprintf("f%02d.go", i)] = body(i)
			}
			h := newHarness(t, tree)
			h.fullResolve(true)
			reader := otherProcess(t, h, true)
			before := graphSeen(t, reader)
			if before != fmt.Sprintf("0 added, %d exact", files-1) {
				t.Skipf("the Go type check did not prove the fixture's calls (%s); no Go toolchain?", before)
			}
			for i := range files {
				h.write(fmt.Sprintf("f%02d.go", i), body(i)+fmt.Sprintf("\nfunc Added%02d() int { return F%02d() }\n", i, i))
			}
			after := fmt.Sprintf("%d added, %d exact", files, 2*files-1)

			var mu sync.Mutex
			seen := map[string]bool{}
			look := func() {
				s := graphSeen(t, reader)
				mu.Lock()
				seen[s] = true
				mu.Unlock()
			}
			// A reader that keeps asking for as long as the pass runs.
			stop, polled := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(polled)
				for {
					select {
					case <-stop:
						return
					default:
						look()
					}
				}
			}()

			clock := time.Unix(1_000_000, 0)
			checks := 0
			afterGoTypesForTest = func() {
				checks++
				clock = clock.Add(5 * time.Second)
				look()
			}
			t.Cleanup(func() { afterGoTypesForTest = nil })
			stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
				RunningAs: harnessBuild, Root: h.root, Engine: engine, BacklogDir: t.TempDir(),
				Atomic: AtomicPass{Files: 200, Budget: 2 * time.Second, LockHeld: lockHeld,
					now: func() time.Time { return clock }, stepped: look},
			})
			close(stop)
			<-polled
			if err != nil {
				t.Fatal(err)
			}
			if stats.Remaining != 0 {
				t.Fatalf("Remaining = %d, want 0", stats.Remaining)
			}
			if checks != 1 {
				t.Errorf("the pass type-checked Go %d times, want once, after its last file", checks)
			}
			if got := graphSeen(t, reader); got != after {
				t.Fatalf("after the pass a reader sees %q, want %q", got, after)
			}
			for s := range seen {
				if s != before && s != after {
					t.Errorf("during the pass a reader saw %q: neither the graph before (%q) nor after (%q)", s, before, after)
				}
			}
		})
	}
}
