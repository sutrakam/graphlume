package pipeline

import (
	"context"
	"maps"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

func externalSiteCount(t *testing.T, h *harness, path string, line int) int {
	t.Helper()
	var n int
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT COUNT(*) FROM external_sites x JOIN files f ON f.id = x.file_id
		 WHERE f.index_run_id = ? AND f.path = ? AND x.line = ?`, h.runID, path, line).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestCompilerExternalCallGetsNoHeuristicEdge: a call the type checker proved
// leaves the repository (a standard-library method) is recorded as an external
// site, and the heuristic resolver, which runs on the same file afterwards,
// does not bind it to a repository method that merely shares the name.
func TestCompilerExternalCallGetsNoHeuristicEdge(t *testing.T) {
	h := newHarness(t, map[string]string{
		"go.mod":    "module example.com/ext\n\ngo 1.22\n",
		"q/q.go":    "package q\n\ntype Log struct{}\n\nfunc (Log) WriteString(s string) {}\n",
		"p/call.go": "package p\n\nimport \"strings\"\n\nfunc Caller() {\n\tstrings.NewReplacer().WriteString(\"x\")\n}\n",
	})
	ctx := context.Background()

	// The compiler's verdict lands before the heuristic pass: this is the order
	// of an incremental run over a file whose sites are already recorded.
	out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root})
	if out.Err != nil {
		t.Fatalf("go types: %v", out.Err)
	}
	if !out.Ran {
		t.Fatalf("go types did not run: %s", out.Reason)
	}
	if out.Check.Goroot == "" {
		t.Skip("no GOROOT can be found without running anything")
	}
	// The chain's start, and each call's own name (a chained call's reference
	// sits at its name, internal/parse/chain.go): NewReplacer and WriteString.
	if n := externalSiteCount(t, h, "p/call.go", 6); n != 3 {
		t.Fatalf("external_sites holds %d rows for the standard-library call chain, want 3", n)
	}

	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if rows := h.edgesInto("WriteString"); len(rows) != 0 {
		t.Fatalf("a call into the standard library was bound to a repository method: %+v", rows)
	}
}

// TestCompilerExternalSiteKeptOpenByRepoCall: a chain with one repository call
// in it starts at the same position as its external calls, so no site is
// recorded there and the repository call keeps its edge; the external call is
// recorded at its own name only.
func TestCompilerExternalSiteKeptOpenByRepoCall(t *testing.T) {
	h := newHarness(t, map[string]string{
		"go.mod":    "module example.com/ext\n\ngo 1.22\n",
		"q/q.go":    "package q\n\nimport \"strings\"\n\ntype Log struct{}\n\nfunc (Log) Next() *strings.Builder { return nil }\n",
		"p/call.go": "package p\n\nimport \"example.com/ext/q\"\n\nfunc Caller(l q.Log) {\n\tl.Next().WriteString(\"x\")\n}\n",
	})
	ctx := context.Background()
	out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root})
	if out.Err != nil || !out.Ran {
		t.Fatalf("go types: ran=%v err=%v %s", out.Ran, out.Err, out.Reason)
	}
	if out.Check.Goroot == "" {
		t.Skip("no GOROOT can be found without running anything")
	}
	if n := externalSiteCount(t, h, "p/call.go", 6); n != 1 {
		t.Fatalf("external_sites holds %d rows for a chain that calls repository code, want 1 (WriteString's name)", n)
	}
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if rows := h.edgesInto("Next"); len(rows) == 0 {
		t.Fatal("the repository call in the chain lost its edge")
	}
	if rows := h.edgesInto("WriteString"); len(rows) != 0 {
		t.Fatalf("the standard-library call was bound to a repository method: %+v", rows)
	}
}

// TestFullBuildSettlesExternalCallsAsAnUpdateDoes: a full build resolves by
// name before the type check runs. A call the check then proves leaves the
// repository must read as an update of the same tree leaves it: unresolved and
// external, not bound to (or ambiguous between) methods that share its name.
func TestFullBuildSettlesExternalCallsAsAnUpdateDoes(t *testing.T) {
	from := map[string]string{
		"go.mod":    "module example.com/ext\n\ngo 1.22\n",
		"q/q.go":    "package q\n\ntype Log struct{}\n\nfunc (Log) Flush() error { return nil }\n\ntype Buf struct{}\n\nfunc (Buf) Flush() error { return nil }\n",
		"p/call.go": "package p\n\nimport \"bufio\"\n\nfunc Caller() error {\n\tw := bufio.NewWriter(nil)\n\treturn w.Flush()\n}\n",
		"p/more.go": "package p\n\nfunc More() {}\n",
	}
	to := maps.Clone(from)
	to["p/call.go"] += "\nfunc Later() { More() }\n"

	full := oracleFull(t, to, true)
	if externalSiteCount(t, full, "p/call.go", 7) == 0 {
		t.Skip("no GOROOT can be found without running anything")
	}
	var resolution string
	var external int
	if err := full.db.QueryRowContext(context.Background(), `
		SELECT r.resolution, r.external FROM symbol_references r JOIN files f ON f.id = r.file_id
		 WHERE f.index_run_id = ? AND f.path = 'p/call.go' AND r.name = 'Flush'`, full.runID).Scan(&resolution, &external); err != nil {
		t.Fatal(err)
	}
	if resolution != "unresolved" || external != 1 {
		t.Errorf("a standard-library call reads %s, external %d after a full build; want unresolved, external 1", resolution, external)
	}
	updated := oracleFull(t, from, true)
	updated.refreshTo(from, to, true, nil)
	compareOracle(t, "external/full-against-update", updated, full, registry.OracleOptions{})
}

// TestExternalCallLosesTheEdgeResolvedBeforeTheCheck: a full build resolves
// before the type check, so the edge is there when the check proves the call
// leaves the repository. It is withdrawn although its target is in a file no
// build of the module holds, and an edge the check says nothing about is not.
func TestExternalCallLosesTheEdgeResolvedBeforeTheCheck(t *testing.T) {
	h := newHarness(t, map[string]string{
		"go.mod": "module example.com/ext\n\ngo 1.22\n",
		"_examples/own/main.go": "package main\n\nimport \"net/http\"\n\ntype Handler struct{}\n\n" +
			"func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {}\n\nfunc main() {\n\tvar h Handler\n\th.ServeHTTP(nil, nil)\n}\n",
		"p/call.go": "package p\n\nimport \"net/http\"\n\nfunc Each(all []http.Handler) {\n\tfor _, handler := range all {\n\t\thandler.ServeHTTP(nil, nil)\n\t}\n}\n",
	})
	ctx := context.Background()
	h.resolveAll()
	if rows := h.edgesInto("ServeHTTP"); len(rows) != 2 {
		t.Fatalf("before the check ServeHTTP has %d callers, want the program's own and the false one: %+v", len(rows), rows)
	}
	out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root})
	if out.Err != nil {
		t.Fatalf("go types: %v", out.Err)
	}
	if out.Check.Goroot == "" {
		t.Skip("no GOROOT can be found without running anything")
	}
	if rows := h.edgesInto("ServeHTTP"); len(rows) != 1 {
		t.Fatalf("after the check ServeHTTP has %d callers, want the program's own: %+v", len(rows), rows)
	}
}
