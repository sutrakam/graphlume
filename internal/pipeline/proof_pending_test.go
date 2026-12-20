package pipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// pendingBase is two pairs of packages: q calls into p, r calls into s. The
// tests edit p and leave r and s alone.
var pendingBase = map[string]string{
	"go.mod": "module example.com/inc\n\ngo 1.22\n",
	"p/p.go": "package p\n\nfunc F() int { return 1 }\n",
	"p/o.go": "package p\n\nfunc Other() int { return 2 }\n",
	"q/q.go": "package q\n\nimport \"example.com/inc/p\"\n\nfunc G() int { return p.F() }\n",
	"r/r.go": "package r\n\nimport \"example.com/inc/s\"\n\nfunc H() int { return s.K() }\n",
	"s/s.go": "package s\n\nfunc K() int { return 3 }\n",
}

// exactCount is how many edges of the harness's run are stored at exact.
func exactCount(t testing.TB, h *harness) int {
	t.Helper()
	var n int
	if err := h.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM edges WHERE index_run_id = ? AND confidence = 'exact'`, h.runID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// freshExact is the exact-edge count of a first index of tree with the type
// check: what an incremental history must agree with.
func freshExact(t *testing.T, tree map[string]string) int {
	t.Helper()
	h := newHarness(t, tree)
	h.fullResolve(true)
	return exactCount(t, h)
}

// withFile is tree with rel set to body.
func withFile(tree map[string]string, rel, body string) map[string]string {
	out := make(map[string]string, len(tree)+1)
	for k, v := range tree {
		out[k] = v
	}
	out[rel] = body
	return out
}

func (h *harness) incremental(opts IncrementalOptions) {
	h.t.Helper()
	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, opts); err != nil {
		h.t.Fatal(err)
	}
}

// TestEditLowersProofItPredates: an incremental pass that no compiler checks
// after an edit lowers the exact edges into and out of the edited file to high
// and says why; the edges between unchanged files stay exact; a resolve proves
// them again, and the run then holds the exact edges a fresh index does.
func TestEditLowersProofItPredates(t *testing.T) {
	h := newHarness(t, pendingBase)
	h.fullResolve(true)
	if got := proofOf(t, h, "G", "F"); got != proved {
		t.Skipf("the Go type check proved no edge here (no Go toolchain?): G>F is %q", got)
	}

	edited := withFile(pendingBase, "p/p.go", "package p\n\nfunc F() int { return 10 }\n")
	h.write("p/p.go", edited["p/p.go"])
	// No resolve: nothing re-proves the call into the edited file.
	h.incremental(IncrementalOptions{Engine: EngineV2, Root: h.root})

	want := "high/compiler " + registry.EditedDetail("go/types (built in)", "p/p.go")
	if got := proofOf(t, h, "G", "F"); got != want {
		t.Fatalf("after the edit G>F is %q, want %q", got, want)
	}
	if got := proofOf(t, h, "H", "K"); got != proved {
		t.Fatalf("H>K joins two unchanged files and is %q, want %q", got, proved)
	}
	if n, err := h.reg.ProofPending(context.Background(), h.runID); err != nil || n != 1 {
		t.Fatalf("ProofPending = %d, %v; want 1", n, err)
	}

	// A resolve proves it again.
	h.fullResolve(true)
	if got := proofOf(t, h, "G", "F"); got != proved {
		t.Fatalf("after resolve G>F is %q, want %q", got, proved)
	}
	if n, _ := h.reg.ProofPending(context.Background(), h.runID); n != 0 {
		t.Fatalf("ProofPending after resolve = %d, want 0", n)
	}
	if got, want := exactCount(t, h), freshExact(t, edited); got != want {
		t.Fatalf("exact edges after edit and resolve: %d, a fresh index has %d", got, want)
	}
	// Prior claims are not rewritten by the round trip: the edge is what a
	// fresh index of the edited tree holds, provenance included.
	fresh := newHarness(t, edited)
	fresh.fullResolve(true)
	diffEdges(t, "after resolve (provenance)", h.edgeProvenance(), fresh.edgeProvenance())
}

// TestBrokenPackageLowersProof is I2: a package that stops parsing leaves the
// compiler's last proof of calls into it standing, lowered to high with the
// reason, so the run holds as many exact edges as a fresh index of the broken
// tree; once the package parses again the proof is exact again.
func TestBrokenPackageLowersProof(t *testing.T) {
	broken := withFile(pendingBase, "p/o.go", "package p\n\nfunc Other() int { return 2 \n")
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) {
			h := newHarness(t, pendingBase)
			h.fullResolve(true)
			if got := proofOf(t, h, "G", "F"); got != proved {
				t.Skipf("the Go type check proved no edge here (no Go toolchain?): G>F is %q", got)
			}
			opts := IncrementalOptions{Resolve: true, Engine: engine, Root: h.root}

			h.write("p/o.go", broken["p/o.go"])
			h.incremental(opts)
			want := "high/compiler " + registry.CarriedDetail("go/types (built in)", "p")
			if got := proofOf(t, h, "G", "F"); got != want {
				t.Fatalf("with p broken G>F is %q, want %q", got, want)
			}
			if got := proofOf(t, h, "H", "K"); got != proved {
				t.Fatalf("H>K is %q, want %q", got, proved)
			}
			if got, want := exactCount(t, h), freshExact(t, broken); got != want {
				t.Fatalf("exact edges with p broken: %d, a fresh index has %d", got, want)
			}
			if n, _ := h.reg.ProofPending(context.Background(), h.runID); n == 0 {
				t.Fatal("ProofPending is 0 with a lowered edge in the run")
			}
			// A resolve while p is still broken cannot prove it and keeps it lowered.
			h.fullResolve(true)
			if got := proofOf(t, h, "G", "F"); got != want {
				t.Fatalf("after resolve with p broken G>F is %q, want %q", got, want)
			}
			if got, want := exactCount(t, h), freshExact(t, broken); got != want {
				t.Fatalf("exact edges after resolve with p broken: %d, a fresh index has %d", got, want)
			}

			h.write("p/o.go", pendingBase["p/o.go"])
			h.incremental(opts)
			if got := proofOf(t, h, "G", "F"); got != proved {
				t.Fatalf("with p fixed G>F is %q, want %q", got, proved)
			}
			if got, want := exactCount(t, h), freshExact(t, pendingBase); got != want {
				t.Fatalf("exact edges with p fixed: %d, a fresh index has %d", got, want)
			}
			if n, _ := h.reg.ProofPending(context.Background(), h.runID); n != 0 {
				t.Fatalf("ProofPending with p fixed = %d, want 0", n)
			}
			for _, e := range callEdges(t, h) {
				if strings.Contains(e, "predates the edit") {
					t.Fatalf("an edge still says it awaits proof: %s", e)
				}
			}
		})
	}
}
