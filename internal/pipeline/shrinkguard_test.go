package pipeline

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
)

// dropUnchangedDefinition makes the next pass lose Keep, a definition of a
// file it does not change, after replacing its files: the fault the shrink
// guard is for.
func dropUnchangedDefinition(t *testing.T, h *harness) {
	t.Helper()
	afterApplyForTest = func(ctx context.Context, _ *registry.Registry, runID int64) {
		if _, err := h.db.ExecWrite(ctx, `DELETE FROM symbols WHERE index_run_id = ? AND name = 'Keep'`, runID); err != nil {
			t.Errorf("inject the loss: %v", err)
		}
	}
	t.Cleanup(func() { afterApplyForTest = nil })
}

// TestSilentShrinkFailsAndPublishesNothing: an incremental pass that leaves a
// file it did not change with fewer definitions fails, and inside an atomic
// pass nothing it wrote is published: the unchanged file keeps its
// definition, and the changed file is still what the index held (audit 2).
func TestSilentShrinkFailsAndPublishesNothing(t *testing.T) {
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) {
			h := newHarness(t, map[string]string{
				"p/a.go": "package p\n\nfunc A() { Keep() }\n",
				"p/b.go": "package p\n\nfunc Keep() {}\n",
			})
			h.write("p/a.go", "package p\n\nfunc A() { Keep() }\n\nfunc Added() {}\n")
			dropUnchangedDefinition(t, h)
			_, err := Refresh(context.Background(), h.reg, h.runID, h.walker, RefreshOptions{
				RunningAs: harnessBuild, Engine: engine,
				Atomic: AtomicPass{Files: 200, Budget: 10 * time.Second, LockHeld: func() bool { return true }},
			})
			if !errors.Is(err, ErrSilentShrink) {
				t.Fatalf("Refresh = %v, want ErrSilentShrink", err)
			}
			names := h.symbolNames()
			if _, ok := names["Keep"]; !ok {
				t.Error("the unchanged file's definition is gone: the pass was published")
			}
			if _, ok := names["Added"]; ok {
				t.Error("the changed file's new definition is visible: the pass was published")
			}
		})
	}
}

// TestSilentShrinkFailsASlicedPass: without an atomic pass the guard still
// fails the pass loudly, and the run is not stamped as updated.
func TestSilentShrinkFailsASlicedPass(t *testing.T) {
	h := newHarness(t, map[string]string{
		"p/a.go": "package p\n\nfunc A() { Keep() }\n",
		"p/b.go": "package p\n\nfunc Keep() {}\n",
	})
	h.write("p/a.go", "package p\n\nfunc A() { Keep() }\n\nfunc Added() {}\n")
	dropUnchangedDefinition(t, h)
	stamp := time.Unix(2_000_000_000, 0)
	_, err := Refresh(context.Background(), h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Now: func() time.Time { return stamp },
	})
	if !errors.Is(err, ErrSilentShrink) {
		t.Fatalf("Refresh = %v, want ErrSilentShrink", err)
	}
	after, err := h.reg.Run(context.Background(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if after.StartedUnix == stamp.Unix() {
		t.Error("the run was stamped as updated after a pass that shrank")
	}
}

// TestNoSilentShrinkOnRealEdits: the guard does not fire on the edits the
// differential harness makes; every pass there runs it (audit 2).
func TestNoSilentShrinkOnRealEdits(t *testing.T) {
	for _, lang := range diffLangs {
		for _, c := range lang.cases {
			t.Run(lang.name+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				h := diffFull(t, lang.base)
				diffApply(t, h, lang.base, c)
				if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker, RefreshOptions{
					RunningAs: harnessBuild, Root: h.root, Engine: EngineV2,
					Atomic: AtomicPass{Files: 200, Budget: 10 * time.Second, LockHeld: func() bool { return true }},
				}); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
