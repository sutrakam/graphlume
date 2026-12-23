package pipeline

import (
	"context"
	"slices"
	"testing"
)

// syncTraced runs one incremental pass under engine and returns what each
// selection rule chose.
func (h *harness) syncTraced(engine Engine) map[string][]string {
	h.t.Helper()
	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		h.t.Fatal(err)
	}
	tr := &SelectionTrace{}
	if _, err := Incremental(WithSelectionTrace(ctx, tr), h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true, Engine: engine}); err != nil {
		h.t.Fatal(err)
	}
	return tr.Rules()
}

// TestJavaPackageSiblingsInvalidatedTogether: a Java package is one
// incremental group. Adding class B to package p re-resolves the other p
// files, which see B without importing it, and nothing outside p is chosen
// for being in a group. The edges then match a full index.
func TestJavaPackageSiblingsInvalidatedTogether(t *testing.T) {
	tree := map[string]string{
		"src/p/A.java": "package p;\n\nclass A {\n  void run() { B.make(); }\n}\n",
		"src/p/C.java": "package p;\n\nclass C {\n  void go() { B.make(); }\n}\n",
		"src/p/D.java": "package p;\n\nclass D {\n  void idle() {}\n}\n",
		"src/q/E.java": "package q;\n\nclass E {\n  void other() {}\n}\n",
	}
	added := "package p;\n\nclass B {\n  static void make() {}\n}\n"
	for _, engine := range []Engine{EngineV1, EngineV2} {
		t.Run(string(engine), func(t *testing.T) {
			h := newHarness(t, tree)
			h.resolveAll()
			h.write("src/p/B.java", added)
			rules := h.syncTraced(engine)
			group := rules["group"]
			for _, p := range []string{"src/p/A.java", "src/p/C.java", "src/p/D.java"} {
				if !slices.Contains(group, p) {
					t.Errorf("%s is in package p beside the added B.java, but the group rule chose %v (all rules: %v)", p, group, rules)
				}
			}
			if slices.Contains(group, "src/q/E.java") {
				t.Errorf("src/q/E.java is in package q, but the group rule chose it: %v", group)
			}

			full := map[string]string{"src/p/B.java": added}
			for p, b := range tree {
				full[p] = b
			}
			want := newHarness(t, full)
			want.resolveAll()
			diffEdges(t, "incremental index", h.edgeSet(), want.edgeSet())
		})
	}
}

// TestBodyOnlyEditSelectsNoGroup: an edit that changes no definition's
// signature leaves the file's group alone; only a change to what the group
// can see re-resolves it.
func TestBodyOnlyEditSelectsNoGroup(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
		"c.go": "package p\n\nfunc C() {}\n",
	})
	h.resolveAll()
	h.write("b.go", "package p\n\nfunc B() { _ = 1 }\n")
	if got := h.syncTraced(EngineV1)["group"]; len(got) != 0 {
		t.Errorf("a body-only edit selected the group %v", got)
	}
}

// TestCSharpNamespaceIsOneGroup: C# files are grouped by the namespace they
// declare, wherever they sit.
func TestCSharpNamespaceIsOneGroup(t *testing.T) {
	h := newHarness(t, map[string]string{
		"x/A.cs": "namespace Shop.Orders\n{\n  class A { void Run() { B.Make(); } }\n}\n",
		"y/C.cs": "namespace Shop.Orders;\n\nclass C { void Go() {} }\n",
		"x/D.cs": "namespace Shop.Billing\n{\n  class D { void Idle() {} }\n}\n",
	})
	h.resolveAll()
	h.write("z/B.cs", "namespace Shop.Orders\n{\n  class B { public static void Make() {} }\n}\n")
	group := h.syncTraced(EngineV1)["group"]
	for _, p := range []string{"x/A.cs", "y/C.cs"} {
		if !slices.Contains(group, p) {
			t.Errorf("%s declares namespace Shop.Orders like the added B.cs, but the group rule chose %v", p, group)
		}
	}
	if slices.Contains(group, "x/D.cs") {
		t.Errorf("x/D.cs declares Shop.Billing, but the group rule chose it: %v", group)
	}
}

// TestCSharpGroupReadsOnlyFilesNamingTheNamespace: choosing a namespace group
// reads the stored text only of C# files whose index holds every word of the
// namespace, not of every C# file in the run. x/E.cs declares another
// namespace and its stored text is made unreadable: reading it would fail
// the pass.
func TestCSharpGroupReadsOnlyFilesNamingTheNamespace(t *testing.T) {
	h := newHarness(t, map[string]string{
		"x/A.cs": "namespace Shop.Orders\n{\n  class A { void Run() { B.Make(); } }\n}\n",
		"y/C.cs": "namespace Shop\n{\n  namespace Orders\n  {\n    class C { void Go() {} }\n  }\n}\n",
		"x/D.cs": "namespace Shop.Billing\n{\n  class D { void Idle() {} }\n}\n",
		"x/E.cs": "namespace Warehouse.Stock\n{\n  class E { void Count() {} }\n}\n",
	})
	h.resolveAll()
	if _, err := h.db.ExecContext(context.Background(), `
		UPDATE file_blobs SET zstd = x'00' WHERE file_id IN (
		  SELECT id FROM files WHERE index_run_id = ? AND path = 'x/E.cs')`, h.runID); err != nil {
		t.Fatal(err)
	}
	h.write("z/B.cs", "namespace Shop.Orders\n{\n  class B { public static void Make() {} }\n}\n")
	group := h.syncTraced(EngineV1)["group"]
	for _, p := range []string{"x/A.cs", "y/C.cs"} {
		if !slices.Contains(group, p) {
			t.Errorf("%s declares namespace Shop.Orders like the added B.cs, but the group rule chose %v", p, group)
		}
	}
	for _, p := range []string{"x/D.cs", "x/E.cs"} {
		if slices.Contains(group, p) {
			t.Errorf("%s declares another namespace, but the group rule chose it: %v", p, group)
		}
	}
}
