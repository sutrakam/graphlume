package pipeline

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
)

var scopedModule = map[string]string{
	"go.mod": "module example.com/p\n\ngo 1.22\n",
	"a/a.go": "package a\n\nfunc A() { helper() }\n\nfunc helper() {}\n",
	"b/b.go": "package b\n\nimport \"example.com/p/a\"\n\nfunc B() { a.A() }\n",
	"c/c.go": "package c\n\nfunc C() { d() }\n\nfunc d() {}\n",
}

// compilerEdgesIn is the run's type-checker edges, as "file src -> dst".
func (h *harness) compilerEdgesIn() []string {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT e.evidence_file || ' ' || s.name || ' -> ' || d.name
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.source = 'compiler' AND e.detail = 'go/types (built in)'
		 ORDER BY 1`, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestCheckGoTypesScopedKeepsProofOutsideTheScope(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, scopedModule)
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root})
	if out.Err != nil || !out.Ran {
		t.Skipf("the type check did not run here: ran=%v err=%v %s", out.Ran, out.Err, out.Reason)
	}
	if out.Check.Goroot == "" {
		t.Skip("no GOROOT can be found without running anything")
	}
	all := h.compilerEdgesIn()
	var inC int
	for _, e := range all {
		if len(e) > 3 && e[:3] == "c/c" {
			inC++
		}
	}
	if inC == 0 || len(all) < 3 {
		t.Fatalf("expected type-checker edges in every package, got %v", all)
	}

	out = CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root, Files: []string{"a/a.go", "b/b.go"}})
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	diffEdges(t, "scoped type check", h.compilerEdgesIn(), all)
}

func TestGoPackagesFromTheIndex(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"go.mod":        "module example.com/p\n\ngo 1.22\n",
		"core/store.go": "package core\n\ntype Store interface {\n\tGet(k string) string\n}\n",
		"impl/impl.go":  "package impl\n\nimport \"example.com/p/core\"\n\nvar _ core.Store\n",
	})
	pkgs, err := h.reg.GoPackages(ctx, h.runID, map[string]string{"": "example.com/p"})
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]int{}
	for i, p := range pkgs {
		by[p.Dir] = i
	}
	core, ok := by["core"]
	if !ok || pkgs[core].ImportPath != "example.com/p/core" || !pkgs[core].InterfaceMethods["Get"] {
		t.Errorf("core package = %+v", pkgs)
	}
	impl, ok := by["impl"]
	if !ok {
		t.Fatalf("no impl package in %+v", pkgs)
	}
	found := false
	for _, imp := range pkgs[impl].Imports {
		if imp == "example.com/p/core" {
			found = true
		}
	}
	if !found {
		t.Errorf("impl imports %v, want example.com/p/core", pkgs[impl].Imports)
	}
}

// TestScopedTypeCheckEndsInTheFullIndexEdges: with engine.gotypes_scope
// affected, an edit ends in the edges, type-checker ones included, that a full
// index with the check holds, under both engines.
func TestScopedTypeCheckEndsInTheFullIndexEdges(t *testing.T) {
	ctx := context.Background()
	edits := map[string]map[string]string{
		"a body edit":       {"a/a.go": "package a\n\nfunc A() { helper(); _ = 1 }\n\nfunc helper() {}\n"},
		"a call is removed": {"b/b.go": "package b\n\nimport \"example.com/p/a\"\n\nfunc B() { _ = a.A }\n"},
		"a file is deleted": {"c/c.go": ""},
	}
	for name, edit := range edits {
		for _, engine := range []Engine{EngineV1, EngineV2} {
			t.Run(name+"/"+string(engine), func(t *testing.T) {
				edited := map[string]string{}
				for k, v := range scopedModule {
					edited[k] = v
				}
				for k, v := range edit {
					if v == "" {
						delete(edited, k)
					} else {
						edited[k] = v
					}
				}
				full := newHarness(t, edited)
				if _, err := Resolve(ctx, full.reg, full.runID, ResolveOptions{}); err != nil {
					t.Fatal(err)
				}
				if out := CheckGoTypes(ctx, full.reg, full.runID, GoTypesOptions{Root: full.root}); out.Err != nil || !out.Ran || out.Check.Goroot == "" {
					t.Skipf("the type check did not run here: %+v", out)
				}

				inc := newHarness(t, scopedModule)
				if _, err := Resolve(ctx, inc.reg, inc.runID, ResolveOptions{}); err != nil {
					t.Fatal(err)
				}
				CheckGoTypes(ctx, inc.reg, inc.runID, GoTypesOptions{Root: inc.root})
				for k, v := range edit {
					if v == "" {
						inc.remove(k)
					} else {
						inc.write(k, v)
					}
				}
				changes, err := Diff(ctx, inc.reg, inc.runID, inc.walker, harnessBuild)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := Incremental(ctx, inc.reg, inc.runID, inc.walker, changes, IncrementalOptions{
					Resolve: true, Engine: engine, Root: inc.root, GoTypesScope: config.GoTypesScopeAffected,
				}); err != nil {
					t.Fatal(err)
				}
				diffEdges(t, "edges", inc.edgeSet(), full.edgeSet())
				diffEdges(t, "type-checker edges", inc.compilerEdgesIn(), full.compilerEdgesIn())
			})
		}
	}
}

// TestGoTypesScopedUnderV2: under engine v2 an edit to one package type-checks
// that package and the packages that import it, never an unrelated one, and
// ends in the edges a full index with the check holds.
func TestGoTypesScopedUnderV2(t *testing.T) {
	ctx := context.Background()
	edited := map[string]string{}
	for k, v := range scopedModule {
		edited[k] = v
	}
	edited["a/a.go"] = "package a\n\n// A does little.\nfunc A() { helper() }\n\nfunc helper() {}\n"

	full := newHarness(t, edited)
	if _, err := Resolve(ctx, full.reg, full.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if out := CheckGoTypes(ctx, full.reg, full.runID, GoTypesOptions{Root: full.root}); out.Err != nil || !out.Ran || out.Check.Goroot == "" {
		t.Skipf("the type check did not run here: %+v", out)
	}

	inc := newHarness(t, scopedModule)
	if _, err := Resolve(ctx, inc.reg, inc.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	CheckGoTypes(ctx, inc.reg, inc.runID, GoTypesOptions{Root: inc.root})
	inc.write("a/a.go", edited["a/a.go"])
	changes, err := Diff(ctx, inc.reg, inc.runID, inc.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Incremental(ctx, inc.reg, inc.runID, inc.walker, changes,
		IncrementalOptions{Resolve: true, Engine: EngineV2, Root: inc.root})
	if err != nil {
		t.Fatal(err)
	}
	if st.GoTypesFiles != 2 { // a/a.go and its importer b/b.go; never c/c.go
		t.Errorf("type-checked %d files, want 2", st.GoTypesFiles)
	}
	diffEdges(t, "edges", inc.edgeSet(), full.edgeSet())
	diffEdges(t, "type-checker edges", inc.compilerEdgesIn(), full.compilerEdgesIn())
}

// TestIncrementalReusesTheGoTypesSession: a long-lived process passes one
// session to every pass, and the type check after an edit takes the
// dependencies an earlier check loaded from it instead of loading them again.
func TestIncrementalReusesTheGoTypesSession(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"go.mod": "module example.com/p\n\ngo 1.22\n",
		"a/a.go": "package a\n\nimport \"strings\"\n\nfunc A() string { return strings.ToUpper(helper()) }\n\nfunc helper() string { return \"x\" }\n",
		"b/b.go": "package b\n\nimport \"example.com/p/a\"\n\nfunc B() string { return a.A() }\n",
	})
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	session := gotypes.NewSession()
	if out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root, Session: session}); out.Err != nil || !out.Ran || out.Check.Goroot == "" {
		t.Skipf("the type check did not run here: %+v", out)
	}
	h.write("a/a.go", "package a\n\nimport \"strings\"\n\nfunc A() string { return strings.ToUpper(helper() + \"y\") }\n\nfunc helper() string { return \"x\" }\n")
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{
		Resolve: true, Root: h.root, GoTypesScope: config.GoTypesScopeAffected, GoTypes: session,
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.GoTypesSessionHits == 0 {
		t.Fatalf("the pass's type check loaded every dependency again: %+v", st)
	}
}
