package pipeline

import (
	"context"
	"testing"
)

// TestRunWideOncePerAncestryPass: a supertype move takes more than one ancestry
// round; the run-wide binders still run once, after the last, under both
// engines. (W4 settled this for capped steps in TestBindersRunOncePerPass; this
// pins the uncapped ancestry loop.)
func TestRunWideOncePerAncestryPass(t *testing.T) {
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) {
			h := newHarness(t, map[string]string{
				"a.py": "class A:\n    def run(self):\n        pass\n",
				"b.py": "from a import A\n\nclass B(A):\n    pass\n",
				"c.py": "from b import B\n\nclass C(B):\n    pass\n\ndef go(c: C):\n    c.run()\n",
			})
			h.resolveAll()
			h.write("b.py", "class B:\n    def run(self):\n        pass\n")
			runs := 0
			runWideHook = func() { runs++ }
			t.Cleanup(func() { runWideHook = nil })
			tr := &SelectionTrace{}
			ctx := WithSelectionTrace(context.Background(), tr)
			changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true, Engine: engine}); err != nil {
				t.Fatal(err)
			}
			if runs != 1 {
				t.Errorf("run-wide binders ran %d times in one pass, want 1 (ancestry rounds: %v)", runs, tr.Rules()["ancestry"])
			}
		})
	}
}
