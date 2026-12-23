package pipeline

import (
	"context"
	"testing"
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
