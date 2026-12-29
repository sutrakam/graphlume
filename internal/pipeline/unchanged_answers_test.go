package pipeline

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// compareFrom sets how many unchanged files a pass must have selected before
// it compares their answers, for one test.
func compareFrom(t *testing.T, n int) {
	t.Helper()
	old := compareAnswersFrom
	compareAnswersFrom = n
	t.Cleanup(func() { compareAnswersFrom = old })
}

// commonNameTree is a Rust crate whose every file calls a `new` of its own.
func commonNameTree(files int) map[string]string {
	tree := map[string]string{"Cargo.toml": "[package]\nname = \"demo\"\nversion = \"0.1.0\"\n"}
	mods := ""
	for i := 0; i < files; i++ {
		mods += fmt.Sprintf("mod m%d;\n", i)
		tree[fmt.Sprintf("src/m%d.rs", i)] = fmt.Sprintf(
			"pub struct T%d;\nimpl T%d { pub fn new() -> Self { T%d } }\npub fn run%d() { let _ = T%d::new(); let _: Vec<u8> = Vec::new(); }\n", i, i, i, i, i)
	}
	tree["src/lib.rs"] = mods
	return tree
}

// TestCommonNameLeavesUnchangedAnswers: a new definition of a name used
// everywhere selects every file that uses it, and the files whose answers it
// does not change are left as they are.
func TestCommonNameLeavesUnchangedAnswers(t *testing.T) {
	for name, body := range map[string]string{
		"method":   "pub struct Added;\nimpl Added { pub fn new() -> Self { Added } }\n",
		"function": "pub fn new() -> u32 { 8 }\n",
	} {
		t.Run(name, func(t *testing.T) {
			tree := commonNameTree(60)
			ops := []equivOp{writeOp("src/added.rs", body)}
			full := newHarness(t, applyOps(tree, ops))
			full.resolveAll()

			h := newHarness(t, tree)
			h.resolveAll()
			h.apply(ops)
			stats := h.syncResolving()
			diffEdges(t, "incremental index", h.edgeSet(), full.edgeSet())
			if stats.ReResolved > 5 {
				t.Errorf("re-resolved %d files for one added `new`, want the added file and few others", stats.ReResolved)
			}
		})
	}
}

// TestMovedAncestryLeavesUnchangedAnswers: a class that changes its base
// selects every file naming a member of either, and the files that call a
// member of their own class by that name are left as they are.
func TestMovedAncestryLeavesUnchangedAnswers(t *testing.T) {
	tree := map[string]string{
		"a.py":     "class A:\n    def save(self):\n        pass\n",
		"b.py":     "class B:\n    def save(self):\n        pass\n",
		"child.py": "from a import A\nfrom b import B\n\n\nclass Child(A):\n    pass\n",
		"use.py":   "from child import Child\n\n\ndef run():\n    c = Child()\n    c.save()\n",
	}
	for i := 0; i < 60; i++ {
		tree[fmt.Sprintf("m%d.py", i)] = fmt.Sprintf(
			"class T%d:\n    def save(self):\n        pass\n\n\ndef run%d():\n    t = T%d()\n    t.save()\n", i, i, i)
	}
	ops := []equivOp{writeOp("child.py", strings.Replace(tree["child.py"], "Child(A)", "Child(B)", 1))}
	full := newHarness(t, applyOps(tree, ops))
	full.resolveAll()
	want := full.answers()
	if !slices.ContainsFunc(want, func(s string) bool {
		return strings.HasPrefix(s, "CALLS") && strings.Contains(s, "run@use.py -> ") && strings.HasSuffix(s, "save@b.py")
	}) {
		t.Fatalf("a full index does not bind the inherited call; this proves nothing:\n%s", strings.Join(want, "\n"))
	}

	h := newHarness(t, tree)
	h.resolveAll()
	h.apply(ops)
	stats := h.syncResolving()
	diffEdges(t, "incremental index", h.answers(), want)
	if stats.ReResolved > 5 {
		t.Errorf("re-resolved %d files for one changed base class, want the changed file, its user and few others", stats.ReResolved)
	}
}

// TestProvenCallsLeaveUnchangedAnswers: an edge the compiler proved stands
// where the resolver would write its own, so a file holding one has not moved.
func TestProvenCallsLeaveUnchangedAnswers(t *testing.T) {
	h := newHarness(t, commonNameTree(60))
	h.resolveAll()
	res, err := h.db.ExecContext(context.Background(), `
		UPDATE edges SET confidence = 'exact', source_id = (SELECT id FROM edge_sources WHERE name = 'compiler')
		 WHERE index_run_id = ? AND kind_id = (SELECT id FROM edge_kinds WHERE name = 'CALLS')`, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n < 60 {
		t.Fatalf("%d calls made proven, want one a file at least", n)
	}
	h.apply([]equivOp{writeOp("src/added.rs", "pub struct Added;\nimpl Added { pub fn new() -> Self { Added } }\n")})
	if stats := h.syncResolving(); stats.ReResolved > 5 {
		t.Errorf("re-resolved %d files for one added `new`, want the added file and few others", stats.ReResolved)
	}
}

// TestAddedMethodReachesCallersThroughItsBaseClass: the caller names nothing
// of the changed file. Its answer moves only through the EXTENDS edge from
// child.py into that file, which replacing the file takes away and resolving
// child.py writes back. Comparing before then would find nothing to change.
func TestAddedMethodReachesCallersThroughItsBaseClass(t *testing.T) {
	compareFrom(t, 0)
	tree := map[string]string{
		"base.py":  "class Base:\n    pass\n",
		"child.py": "from base import Base\n\n\nclass Child(Base):\n    pass\n",
		"other.py": "class Other:\n    def settle(self):\n        pass\n\n\nclass Third:\n    def settle(self):\n        pass\n",
		"use.py":   "from child import Child\n\n\ndef run():\n    c = Child()\n    c.settle()\n",
	}
	ops := []equivOp{writeOp("base.py", "class Base:\n    def settle(self):\n        pass\n")}
	full := newHarness(t, applyOps(tree, ops))
	full.resolveAll()
	want := full.answers()
	if !slices.ContainsFunc(want, func(s string) bool {
		return strings.HasPrefix(s, "CALLS") && strings.Contains(s, "run@use.py -> ") && strings.HasSuffix(s, "settle@base.py")
	}) {
		t.Fatalf("a full index does not bind the inherited call; this proves nothing:\n%s", strings.Join(want, "\n"))
	}

	h := newHarness(t, tree)
	h.resolveAll()
	h.apply(ops)
	h.syncResolving()
	diffEdges(t, "incremental index", h.answers(), want)
}

// TestComparedAnswersEquivalence is TestIncrementalEquivalence with every
// unchanged file compared, however few there are, in one step and in steps of
// two files.
func TestComparedAnswersEquivalence(t *testing.T) {
	compareFrom(t, 0)
	for _, tc := range equivalenceCases {
		for _, limit := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s/cap%d", tc.name, limit), func(t *testing.T) {
				full := newHarness(t, applyOps(tc.tree, tc.ops))
				full.resolveAll()
				want := full.answers()

				inc := newHarness(t, tc.tree)
				inc.resolveAll()
				inc.apply(tc.ops)
				if limit == 0 {
					inc.syncResolving()
				} else {
					inc.syncInSteps(limit)
				}
				diffEdges(t, "incremental index", inc.answers(), want)
			})
		}
	}
}

// syncInSteps brings the index up to date re-resolving at most limit
// unchanged files a step, as the watcher does.
func (h *harness) syncInSteps(limit int) {
	h.t.Helper()
	dir := h.t.TempDir()
	for i := 0; ; i++ {
		if i == 200 {
			h.t.Fatal("the resolve queue never empties")
		}
		st, err := Refresh(context.Background(), h.reg, h.runID, h.walker, RefreshOptions{
			RunningAs: harnessBuild, ResolveCap: limit, BacklogDir: dir, Batch: 50,
		})
		if err != nil {
			h.t.Fatal(err)
		}
		if st.Remaining == 0 {
			return
		}
	}
}

// answers is edgeSet plus the outcome of every reference, and what each file
// is recorded as importing.
func (h *harness) answers() []string {
	h.t.Helper()
	out := h.edgeSet()
	for _, q := range []string{`
		SELECT 'ref ' || f.path || ':' || r.start_line || ':' || r.start_col || ' ' || r.kind || ' ' || r.receiver || '.' || r.name || ' '
		       || r.resolution || ' ' || r.external || ' ' || COALESCE(s.fqn, '')
		  FROM symbol_references r JOIN files f ON f.id = r.file_id LEFT JOIN symbols s ON s.id = r.resolved_symbol_id
		 WHERE r.index_run_id = ?`, `
		SELECT 'imports ' || f.path || ' ' || COALESCE(d.path, t.target_id)
		  FROM file_import_targets t JOIN files f ON f.id = t.file_id LEFT JOIN files d ON d.id = t.target_id
		 WHERE t.index_run_id = ?`} {
		rows, err := h.db.QueryContext(context.Background(), q, h.runID)
		if err != nil {
			h.t.Fatal(err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				h.t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			h.t.Fatal(err)
		}
		_ = rows.Close()
	}
	return out
}
