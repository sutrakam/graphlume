package cli

import (
	stdctx "context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/governor"
)

// useGovernorDir points the slots at a private directory and returns it.
func useGovernorDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := governorDir
	governorDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { governorDir = old })
	return dir
}

// fillSlots holds every background slot, as a busy machine does.
func fillSlots(t *testing.T, dir string) []*governor.Slot {
	t.Helper()
	var held []*governor.Slot
	for i := 0; i < backgroundSlots(); i++ {
		s, err := governor.Acquire(stdctx.Background(), dir, backgroundSlots(), 0)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, s)
	}
	t.Cleanup(func() {
		for _, s := range held {
			s.Release()
		}
	})
	return held
}

func TestGovernorSlotsFollowTheMachine(t *testing.T) {
	parallelTest(t)
	if n := backgroundSlots(); n < 2 || n > 4 {
		t.Fatalf("backgroundSlots() = %d, want 2..4", n)
	}
}

// TestGovernorBackgroundPassesSerialise: more watch bulk passes than slots
// never run more than the slots allow, and each one finishes.
func TestGovernorBackgroundPassesSerialise(t *testing.T) {
	useGovernorDir(t)
	n := backgroundSlots() + 1
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := bulkReindex(stdctx.Background(), t.TempDir()+"/x.lock", 30*time.Second, false, func() error {
				c := running.Add(1)
				for p := peak.Load(); c > p && !peak.CompareAndSwap(p, c); p = peak.Load() {
				}
				time.Sleep(200 * time.Millisecond)
				running.Add(-1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if int(peak.Load()) > backgroundSlots() {
		t.Fatalf("%d passes ran at once, the machine allows %d", peak.Load(), backgroundSlots())
	}
}

// TestGovernorBusyMachineLeavesTheWork: with every slot taken a background
// pass reports busy (fs.ErrLocked) without running, and runs once one frees.
func TestGovernorBusyMachineLeavesTheWork(t *testing.T) {
	held := fillSlots(t, useGovernorDir(t))
	ran := false
	err := bulkReindex(stdctx.Background(), t.TempDir()+"/reindex.lock", 150*time.Millisecond, false, func() error { ran = true; return nil })
	if !errors.Is(err, fs.ErrLocked) || ran {
		t.Fatalf("err %v ran %v, want ErrLocked and not run", err, ran)
	}
	held[0].Release()
	if err := bulkReindex(stdctx.Background(), t.TempDir()+"/reindex.lock", 5*time.Second, false, func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("after a release: err %v ran %v", err, ran)
	}
}

// TestGovernorNeverBlocksTheAgent: with every slot taken, an agent's tool call
// still picks up the edit it just made, at once.
func TestGovernorNeverBlocksTheAgent(t *testing.T) {
	fillSlots(t, useGovernorDir(t))
	root, inv := editSession(t, true)
	_, _ = ask(t, inv, "symbol", `{"name":"Beta"}`)
	writeFiles(t, root, map[string]string{"b.go": "package edit\n\nfunc Beta() int { return Alpha() + 1 }\n"})
	time.Sleep(checkFloor + 100*time.Millisecond)
	start := time.Now()
	_, p := ask(t, inv, "symbol", `{"name":"Beta"}`)
	if len(p.Items) == 0 || p.Provenance.IndexBusy {
		t.Fatalf("the agent's edit was not picked up with the machine busy: %+v", p.Provenance)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the call took %v with every slot taken", took)
	}
}
