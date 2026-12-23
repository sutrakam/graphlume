package pipeline

import (
	"fmt"
	"testing"
)

// crossingTree: `defs` subprojects, each defining run() and calling it. The
// module stems differ, because the import rule selects importers by stem.
func crossingTree(defs int) map[string]string {
	tree := map[string]string{}
	for i := 0; i < defs; i++ {
		tree[fmt.Sprintf("services/s%d/impl%d.js", i, i)] = "export function run(x) {\n  return x;\n}\n"
		tree[fmt.Sprintf("services/s%d/use.js", i)] = fmt.Sprintf("import { run } from './impl%d';\n\nexport function go() {\n  run(1);\n}\n", i)
	}
	return tree
}

func implPath(i int) string { return fmt.Sprintf("services/s%d/impl%d.js", i, i) }

func TestCrossingSelectsOnlyTheScope(t *testing.T) {
	h := newHarness(t, crossingTree(10))
	h.resolveAll()
	// run goes from 10 definitions to 9, both over the cap: only s3 can see it.
	h.write(implPath(3), "export function walk(x) {\n  return x;\n}\n")
	st := h.syncWith(EngineV2)
	// impl3.js itself and its importer use.js; never the other nine subprojects.
	if st.ReResolved > 2 {
		t.Errorf("re-resolved %d files for a change inside one subproject of a name with 10 definitions, want <= 2", st.ReResolved)
	}
}

func TestCrossingEquivalence(t *testing.T) {
	for _, tc := range []struct {
		name string
		defs int
		ops  []equivOp
	}{
		{"9 to 8 by delete", 9, []equivOp{removeOp(implPath(8))}},
		{"8 to 9 by add", 8, []equivOp{writeOp(implPath(8), "export function run(x) {\n  return x;\n}\n")}},
		{"10 to 10 sibling added", 10, []equivOp{writeOp(implPath(3), "export function run(x) {\n  return x;\n}\n\nexport function extra() {}\n")}},
		{"10 rename away", 10, []equivOp{writeOp(implPath(3), "export function walk(x) {\n  return x;\n}\n")}},
		{"9 to 8 by rename", 9, []equivOp{writeOp(implPath(0), "export function walk(x) {\n  return x;\n}\n")}},
		{"12 to 13 by a new file", 12, []equivOp{writeOp("services/s3/extra.js", "export function run(y) {\n  return y;\n}\n")}},
		{"12 to 11 by delete", 12, []equivOp{removeOp(implPath(3))}},
		{"12, an unrelated file added", 12, []equivOp{writeOp("services/s5/other.js", "export function other() {}\n")}},
		{"12, an importer deleted", 12, []equivOp{removeOp("services/s6/use.js")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkEquivalent(t, crossingTree(tc.defs), tc.ops, EngineV2)
		})
	}
}

func TestCrossingStaysNarrowWhenAFileIsAdded(t *testing.T) {
	h := newHarness(t, crossingTree(12))
	h.resolveAll()
	// run goes from 12 definitions to 13, both over the cap, from a new file in s3.
	h.write("services/s3/extra.js", "export function run(y) {\n  return y;\n}\n")
	st := h.syncWith(EngineV2)
	// extra.js, and in s3 impl3.js and use.js; never the other eleven subprojects.
	if st.ReResolved > 3 {
		t.Errorf("re-resolved %d files after adding one definition of a name with 12, want <= 3", st.ReResolved)
	}
}

func TestCrossingStaysNarrowWhenAFileIsDeleted(t *testing.T) {
	h := newHarness(t, crossingTree(12))
	h.resolveAll()
	h.remove(implPath(3)) // 12 to 11 definitions, both over the cap
	st := h.syncWith(EngineV2)
	if st.ReResolved > 2 {
		t.Errorf("re-resolved %d files after deleting one definition of a name with 12, want <= 2", st.ReResolved)
	}
}
