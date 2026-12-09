package pipeline

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// A definition's signature and its body are hashed apart (symbols.sig_hash,
// symbols.body_hash; gap K7): an edit that moves only the body keeps every
// edge into the definition and re-resolves only the edited file, while an
// edit to anything a caller can see re-resolves the callers. Engine v2, the
// in-place path that keeps definition ids (docs/design/stable-symbol-ids.md).

var sigTree = map[string]string{
	"go.mod":      "module example.com/p\n\ngo 1.22\n",
	"lib/lib.go":  "package lib\n\ntype T struct{}\n\nfunc Target() int {\n\treturn 1\n}\n\nfunc (t T) M() int {\n\treturn 2\n}\n",
	"cmd/main.go": "package main\n\nimport \"example.com/p/lib\"\n\nfunc main() {\n\tlib.Target()\n\tvar v lib.T\n\tv.M()\n}\n",
	"web/a.ts":    "export function target(): number {\n  return 1;\n}\n",
	"web/b.ts":    "import { target } from './a';\n\nexport function caller(): number {\n  return target();\n}\n",
}

// TestBodyOnlyEditSkipsDependents: editing a function body re-resolves the
// edited file, not the files that import or call it.
func TestBodyOnlyEditSkipsDependents(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"lib/lib.go", "package lib\n\ntype T struct{}\n\nfunc Target() int {\n\tx := 3\n\treturn x\n}\n\nfunc (t T) M() int {\n\treturn 2\n}\n"},
		{"web/a.ts", "export function target(): number {\n  const x = 3;\n  return x;\n}\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			h := newHarness(t, sigTree)
			h.resolveAll()
			h.write(tc.path, tc.body)
			stats := h.syncWith(EngineV2)
			if !slices.Equal(stats.ReResolvedPaths, []string{tc.path}) {
				t.Errorf("a body-only edit of %s re-resolved %v, want only the file itself", tc.path, stats.ReResolvedPaths)
			}
			if stats.BodyOnlyDefinitions == 0 {
				t.Errorf("BodyOnlyDefinitions = 0 after a body-only edit of %s", tc.path)
			}
		})
	}
}

// TestReceiverChangeIsSignatureChange: a Go method whose receiver moves from
// T to *T changes the method set callers see, though nothing else on the
// line does. It is a signature change, so the calling file is resolved again.
func TestReceiverChangeIsSignatureChange(t *testing.T) {
	h := newHarness(t, sigTree)
	h.resolveAll()
	h.write("lib/lib.go", strings.Replace(sigTree["lib/lib.go"], "func (t T) M()", "func (t *T) M()", 1))
	stats := h.syncWith(EngineV2)
	if !slices.Contains(stats.ReResolvedPaths, "cmd/main.go") {
		t.Errorf("a receiver change re-resolved %v, want cmd/main.go among them", stats.ReResolvedPaths)
	}
	if stats.BodyOnlyDefinitions != 0 {
		t.Errorf("BodyOnlyDefinitions = %d after a receiver change, want 0", stats.BodyOnlyDefinitions)
	}
}

// sigFixtures are the three repositories TestIncrementalEqualsFullAfterEdits
// edits: one Go, one TypeScript, one Python. Each file holds the functions
// sigEdit rewrites, named f0..fN, and calls into the next file.
var sigFixtures = []map[string]string{
	{
		"go.mod":      "module example.com/r\n\ngo 1.22\n",
		"a/a.go":      "package a\n\ntype T struct{}\n\nfunc F0(x int) int {\n\treturn x\n}\n\nfunc (t T) F1() int {\n\treturn 1\n}\n",
		"b/b.go":      "package b\n\nimport \"example.com/r/a\"\n\nfunc F2() int {\n\tvar t a.T\n\treturn a.F0(1) + t.F1()\n}\n",
		"c/c.go":      "package c\n\nimport \"example.com/r/b\"\n\nfunc F3() int {\n\treturn b.F2()\n}\n",
		"cmd/main.go": "package main\n\nimport \"example.com/r/c\"\n\nfunc main() {\n\tc.F3()\n}\n",
	},
	{
		"src/a.ts": "export function f0(x: number): number {\n  return x;\n}\n\nexport class K {\n  f1(): number {\n    return 1;\n  }\n}\n",
		"src/b.ts": "import { f0, K } from './a';\n\nexport function f2(): number {\n  return f0(1) + new K().f1();\n}\n",
		"src/c.ts": "import { f2 } from './b';\n\nexport function f3(): number {\n  return f2();\n}\n",
	},
	{
		"pkg/__init__.py": "",
		"pkg/a.py":        "def f0(x):\n    return x\n\n\nclass K:\n    def f1(self):\n        return 1\n",
		"pkg/b.py":        "from pkg.a import f0, K\n\n\ndef f2():\n    return f0(1) + K().f1()\n",
		"pkg/c.py":        "from pkg.b import f2\n\n\ndef f3():\n    return f2()\n",
	},
}

// sigEdit applies one random edit to a file of tree: a body edit, a
// parameter added, a rename, a decorator or receiver change, a new function,
// or a call added. It returns a description for the report.
func sigEdit(r *rand.Rand, tree map[string]string, n int) string {
	var paths []string
	for p := range tree {
		if strings.HasSuffix(p, ".go") || strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".py") {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	p := paths[r.IntN(len(paths))]
	body := tree[p]
	ext := p[strings.LastIndexByte(p, '.'):]
	type rewrite struct{ what, from, to string }
	var options []rewrite
	switch ext {
	case ".go":
		options = []rewrite{
			{"body", "\treturn ", fmt.Sprintf("\t_ = %d\n\treturn ", n)},
			{"parameter", "(x int)", "(x int, y int)"},
			{"parameter type", "(x int)", "(x int64)"},
			{"receiver", "(t T)", "(t *T)"},
			{"receiver back", "(t *T)", "(t T)"},
			{"rename", "F0(", "G0("},
			{"rename back", "G0(", "F0("},
		}
	case ".ts":
		options = []rewrite{
			{"body", "  return ", fmt.Sprintf("  const v%d = %d;\n  return ", n, n)},
			{"parameter", "(x: number)", "(x: number, y?: number)"},
			{"rename", "f0", "g0"},
			{"rename back", "g0", "f0"},
			{"result", "f2(): number", "f2(): any"},
		}
	case ".py":
		options = []rewrite{
			{"body", "    return ", fmt.Sprintf("    v%d = %d\n    return ", n, n)},
			{"parameter", "def f0(x):", "def f0(x, y=None):"},
			{"decorator", "def f2():", "@staticmethod\ndef f2():"},
			{"rename", "f0", "g0"},
			{"rename back", "g0", "f0"},
		}
	}
	for _, i := range r.Perm(len(options)) {
		o := options[i]
		if strings.Contains(body, o.from) {
			tree[p] = strings.Replace(body, o.from, o.to, 1)
			return fmt.Sprintf("%s: %s", p, o.what)
		}
	}
	// Nothing applied: add a function that calls the first one the file has.
	name := fmt.Sprintf("added%d", n)
	switch ext {
	case ".go":
		tree[p] = body + fmt.Sprintf("\nfunc %s() {}\n", strings.ToUpper(name[:1])+name[1:])
	case ".ts":
		tree[p] = body + fmt.Sprintf("\nexport function %s(): void {}\n", name)
	case ".py":
		tree[p] = body + fmt.Sprintf("\n\ndef %s():\n    pass\n", name)
	}
	return fmt.Sprintf("%s: add %s", p, name)
}

// symbolSet is the run's definitions with their hashes, for comparing an
// incremental index with a full one.
func (h *harness) symbolSet() []string {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT s.kind, s.fqn, f.path, COALESCE(s.signature, ''), COALESCE(s.sig_hash, 0), COALESCE(s.body_hash, 0)
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? ORDER BY 1, 2, 3, 4, 5, 6`, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var kind, fqn, path, sig string
		var sh, bh int64
		if err := rows.Scan(&kind, &fqn, &path, &sig, &sh, &bh); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s %s@%s %q sig=%x body=%x", kind, fqn, path, sig, sh, bh))
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestIncrementalEqualsFullAfterEdits: 50 seeded random edits over three
// fixture repositories, each applied incrementally (engine v2) and compared
// with a full index of the same tree: the edges and the definitions, hashes
// included, are identical.
func TestIncrementalEqualsFullAfterEdits(t *testing.T) {
	const edits = 50
	r := rand.New(rand.NewPCG(7, 32))
	incs := make([]*harness, len(sigFixtures))
	trees := make([]map[string]string, len(sigFixtures))
	for i, fx := range sigFixtures {
		trees[i] = map[string]string{}
		for p, b := range fx {
			trees[i][p] = b
		}
		incs[i] = newHarness(t, trees[i])
		incs[i].resolveAll()
	}
	var log []string
	for n := 0; n < edits; n++ {
		i := n % len(sigFixtures)
		before := map[string]string{}
		for p, b := range trees[i] {
			before[p] = b
		}
		desc := sigEdit(r, trees[i], n)
		log = append(log, desc)
		for p, b := range trees[i] {
			if before[p] != b {
				incs[i].write(p, b)
			}
		}
		incs[i].syncWith(EngineV2)

		full := newHarness(t, trees[i])
		full.resolveAll()
		ok := true
		if got, want := incs[i].edgeSet(), full.edgeSet(); !slices.Equal(got, want) {
			ok = false
			diffEdges(t, fmt.Sprintf("edit %d (%s) edges", n, desc), got, want)
		}
		if got, want := incs[i].symbolSet(), full.symbolSet(); !slices.Equal(got, want) {
			ok = false
			t.Errorf("edit %d (%s): definitions differ\nincremental: %v\nfull:        %v", n, desc, got, want)
		}
		if !ok {
			t.Fatalf("edits so far:\n%s", strings.Join(log, "\n"))
		}
	}
}
