package pipeline

import (
	"context"
	"sort"
	"strings"
	"testing"
)

// sameLineFixture holds definitions that start (and end) on one line: a C#
// method with a local function in it, two JavaScript functions side by side,
// and a Terraform provider block, which is indexed as two symbols of one span.
var sameLineFixture = map[string]string{
	"H.cs": `public class Service
{
    void Local() { int Add(int a, int b) => a + b; System.Console.WriteLine(Add(1, 2)); var l = (int x) => Helper.Twice(x); }
}

public static class Helper
{
    public static int Twice(this int x) => x * 2;
}
`,
	"c.js": "function left() { return shared(1); } function right() { return shared(2); }\n\nfunction shared(n) { return n; }\n",
	"r.tf": "provider \"aws\" { region = var.region }\n\nvariable \"region\" {\n  type    = string\n  default = \"us-east-1\"\n}\n",
}

// sameLineEdges is the harness's edges, each named by what does not change
// between two indexes of one tree.
func sameLineEdges(t *testing.T, h *harness) []string {
	t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT sf.path || ':' || src.kind || ':' || src.name || ' -> ' || df.path || ':' || d.kind || ':' || d.name
		       || ' @' || e.evidence_line || ':' || e.evidence_col || ' ' || e.confidence
		  FROM edges_v e
		  JOIN symbols src ON src.id = e.src_id JOIN files sf ON sf.id = src.file_id
		  JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
		 WHERE e.index_run_id = ?`, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// sameLineEdited is the fixture with a comment added to the end of each file:
// every definition is where it was.
func sameLineEdited() map[string]string {
	out := map[string]string{}
	for p, body := range sameLineFixture {
		mark := "//"
		if strings.HasSuffix(p, ".tf") {
			mark = "#"
		}
		out[p] = body + mark + " edited\n"
	}
	return out
}

// TestSameLineDefinitionsAttributeCallsTheSameEveryRun: which of two
// definitions starting on one line a call was attributed to followed the order
// SQLite happened to return them in. An index from scratch and a refresh of
// the same tree read them in different orders, so the same call had a
// different caller depending on how the index had been brought up to date.
func TestSameLineDefinitionsAttributeCallsTheSameEveryRun(t *testing.T) {
	want := strings.Join(sameLineEdges(t, oracleFull(t, sameLineEdited(), false)), "\n  ")
	for i := 0; i < 20; i++ {
		// From scratch, again.
		if got := strings.Join(sameLineEdges(t, oracleFull(t, sameLineEdited(), false)), "\n  "); got != want {
			t.Fatalf("full index %d differs from the first\nfirst:\n  %s\nthis one:\n  %s", i, want, got)
		}
		// And by refreshing an index of the tree before the edit.
		h := oracleFull(t, sameLineFixture, false)
		h.refreshTo(sameLineFixture, sameLineEdited(), false, nil)
		if got := strings.Join(sameLineEdges(t, h), "\n  "); got != want {
			t.Fatalf("refresh %d differs from a full index of the same tree\nfull:\n  %s\nrefreshed:\n  %s", i, want, got)
		}
	}
	// The calls on a line two definitions share belong to the one whose
	// columns hold them.
	for _, edge := range []string{
		"H.cs:method:Local -> H.cs:function:Add @3:76 high",
		"H.cs:method:Local -> H.cs:method:Twice @3:107 high",
		"c.js:function:left -> c.js:function:shared @1:25 high",
		"c.js:function:right -> c.js:function:shared @1:64 high",
		// The deployment unit stands for the provider block's line.
		"r.tf:deployment_unit:aws -> r.tf:variable:var.region @1:26 high",
	} {
		if !strings.Contains(want, edge) {
			t.Errorf("missing edge %q; edges:\n  %s", edge, want)
		}
	}
}
