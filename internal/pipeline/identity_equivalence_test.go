package pipeline

import (
	"context"
	"testing"
)

// signatureFlagCases change only a flag the resolver judges a candidate by:
// C `static`, Java `private`, Rust #[cfg], a Ruby singleton, a PHP trait. A
// change to one of them changes which definition a call in ANOTHER file binds
// to, so the incremental index must re-resolve that file. Before
// SymbolSignature carried the flags (M8), dropping `static` left main.c's call
// unresolved while a full index bound it; adding it passed only because
// ReplaceFile gave every symbol a new id.
var signatureFlagCases = []struct {
	name string
	tree map[string]string
	ops  []equivOp
}{
	{
		name: "C function loses static",
		tree: map[string]string{
			"c/lib.c":  "static int util(int x){ return x; }\n",
			"c/main.c": "int main(void){ return util(1); }\n",
		},
		ops: []equivOp{writeOp("c/lib.c", "int util(int x){ return x; }\n")},
	},
	{
		name: "C function gains static",
		tree: map[string]string{
			"c/lib.c":  "int util(int x){ return x; }\n",
			"c/main.c": "int main(void){ return util(1); }\n",
		},
		ops: []equivOp{writeOp("c/lib.c", "static int util(int x){ return x; }\n")},
	},
	{
		name: "Java member gains private",
		tree: map[string]string{
			"java/Base.java": "class Base { void m(){} }\n",
			"java/Sub.java":  "class Sub extends Base { void t(){ m(); } }\n",
		},
		ops: []equivOp{writeOp("java/Base.java", "class Base { private void m(){} }\n")},
	},
	{
		name: "Java member loses private",
		tree: map[string]string{
			"java/Base.java": "class Base { private void m(){} }\n",
			"java/Sub.java":  "class Sub extends Base { void t(){ m(); } }\n",
		},
		ops: []equivOp{writeOp("java/Base.java", "class Base { void m(){} }\n")},
	},
	{
		name: "Rust function loses cfg",
		tree: map[string]string{
			"src/a.rs":    "#[cfg(test)]\nfn helper() -> i32 { 1 }\n",
			"src/b.rs":    "fn helper() -> i32 { 2 }\n",
			"src/main.rs": "fn main() { helper(); }\n",
		},
		ops: []equivOp{writeOp("src/a.rs", "fn helper() -> i32 { 1 }\n")},
	},
	{
		name: "Ruby method becomes a singleton",
		tree: map[string]string{
			"lib/a.rb": "class A\n  def run\n  end\nend\n",
			"lib/b.rb": "class B\n  def go\n    A.run\n  end\nend\n",
		},
		ops: []equivOp{writeOp("lib/a.rb", "class A\n  def self.run\n  end\nend\n")},
	},
	{
		name: "PHP interface becomes a trait",
		tree: map[string]string{
			"a.php": "<?php\ninterface T { function m(); }\n",
			"b.php": "<?php\nclass Base { function m() {} }\nclass C extends Base { use T; function t() { $this->m(); } }\n",
		},
		ops: []equivOp{writeOp("a.php", "<?php\ntrait T { function m() {} }\n")},
	},
}

// TestSignatureFlagEquivalence: a flag-only edit converges to the full index.
func TestSignatureFlagEquivalence(t *testing.T) {
	for _, tc := range signatureFlagCases {
		t.Run(tc.name, func(t *testing.T) {
			full := newHarness(t, applyOps(tc.tree, tc.ops))
			full.resolveAll()
			want := full.edgeSet()

			inc := newHarness(t, tc.tree)
			inc.resolveAll()
			inc.apply(tc.ops)
			inc.syncResolving()
			diffEdges(t, "incremental index", inc.edgeSet(), want)
		})
	}
}

// syncWith brings h up to date as `graphlume index` does, under one engine.
func (h *harness) syncWith(engine Engine) IncrementalStats {
	h.t.Helper()
	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		h.t.Fatal(err)
	}
	stats, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true, Engine: engine})
	if err != nil {
		h.t.Fatal(err)
	}
	return stats
}

// checkEquivalent indexes tree, applies ops incrementally under engine and
// compares the edges with a full index of the result. It returns the stats of
// the incremental pass.
func checkEquivalent(t *testing.T, tree map[string]string, ops []equivOp, engine Engine) IncrementalStats {
	t.Helper()
	full := newHarness(t, applyOps(tree, ops))
	full.resolveAll()
	want := full.edgeSet()

	inc := newHarness(t, tree)
	inc.resolveAll()
	inc.apply(ops)
	stats := inc.syncWith(engine)
	diffEdges(t, string(engine)+" incremental index", inc.edgeSet(), want)
	inc.resolveAll()
	diffEdges(t, string(engine)+" incremental index then resolve", inc.edgeSet(), want)
	return stats
}

func TestEngineFromDefaultsToV1(t *testing.T) {
	for in, want := range map[string]Engine{"": EngineV1, "v1": EngineV1, "v2": EngineV2, "V2": EngineV1, "x": EngineV1} {
		if got := EngineFrom(in); got != want {
			t.Errorf("EngineFrom(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestIncrementalEquivalenceV2: every case the v1 engine is held to, under v2.
func TestIncrementalEquivalenceV2(t *testing.T) {
	for _, tc := range equivalenceCases {
		t.Run(tc.name, func(t *testing.T) {
			checkEquivalent(t, tc.tree, tc.ops, EngineV2)
		})
	}
	for _, tc := range signatureFlagCases {
		t.Run("flag/"+tc.name, func(t *testing.T) {
			checkEquivalent(t, tc.tree, tc.ops, EngineV2)
		})
	}
}

// TestIncrementalReResolvesOnlyWhatChangedV2 is the v2 twin of the pinned v1
// test: a body-only edit keeps B's id, so a.go's edge into B survives and only
// b.go is resolved again.
func TestIncrementalReResolvesOnlyWhatChangedV2(t *testing.T) {
	tree := map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	}
	for i := 0; i < 20; i++ {
		tree["u"+string(rune('a'+i))+".go"] = "package p\n\nfunc U" + string(rune('A'+i)) + "() {}\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.write("b.go", "package p\n\nfunc B() { _ = 1 }\n")
	stats := h.syncWith(EngineV2)
	if stats.ReResolved != 1 {
		t.Errorf("re-resolved %d files after a body edit to b.go under v2, want 1 (b.go)", stats.ReResolved)
	}
	if stats.IdentityFallbacks != 0 {
		t.Errorf("%d identity fallbacks, want 0", stats.IdentityFallbacks)
	}
}

func TestSummaryCutoffOnBodyEdit(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.py": "from b import Base\n\nclass A(Base):\n    def run(self):\n        return 1\n",
		"b.py": "class Base:\n    pass\n",
	})
	h.resolveAll()
	h.write("a.py", "from b import Base\n\nclass A(Base):\n    def run(self):\n        return 2\n")
	if st := h.syncWith(EngineV2); st.SummaryCutoffs != 1 {
		t.Errorf("body edit: %d cutoffs, want 1", st.SummaryCutoffs)
	}
	h.write("a.py", "from b import Base\n\nclass A(Base):\n    def walk(self):\n        return 2\n")
	if st := h.syncWith(EngineV2); st.SummaryCutoffs != 0 {
		t.Errorf("declaration edit: %d cutoffs, want 0", st.SummaryCutoffs)
	}
}
