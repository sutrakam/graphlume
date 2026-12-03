package pipeline

import "testing"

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
