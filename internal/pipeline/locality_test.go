package pipeline

import "testing"

// TestUnderTheCapStaysWide: c.js imports nothing, yet its call binds to
// b.js's run because only that definition takes two arguments. Changing
// b.js's arity must re-resolve c.js, so no import-based narrowing may apply
// to a name with this few definitions (Correction 11).
func TestUnderTheCapStaysWide(t *testing.T) {
	tree := map[string]string{
		"a/a.js": "export function run(x) {\n  return x;\n}\n",
		"b/b.js": "export function run(x, y) {\n  return x;\n}\n",
		"c/c.js": "export function go() {\n  run(1, 2);\n}\n",
	}
	ops := []equivOp{writeOp("b/b.js", "export function run(x) {\n  return x;\n}\n")}
	checkEquivalent(t, tree, ops, EngineV2)
}

// TestCrossingImportScopeIsExact: use.js of another subproject imports a file
// of the same stem as the changed one. The stem heuristic selects it; the
// resolver's own import targets do not.
func TestCrossingImportScopeIsExact(t *testing.T) {
	tree := map[string]string{}
	for i := 0; i < 10; i++ {
		dir := string(rune('a' + i))
		tree["svc/"+dir+"/impl.js"] = "export function run(x) {\n  return x;\n}\n"
		tree["svc/"+dir+"/use.js"] = "import { run } from './impl';\n\nexport function go() {\n  run(1);\n}\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.write("svc/d/impl.js", "export function walk(x) {\n  return x;\n}\n")
	st := h.syncWith(EngineV2)
	if st.ReResolved > 2 {
		t.Errorf("re-resolved %d files, want <= 2 (impl.js and its own importer)", st.ReResolved)
	}
}
