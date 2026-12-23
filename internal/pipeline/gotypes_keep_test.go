package pipeline

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// edgeProvenance is the run's edges with the fields a kept compiler row must
// also match a full index on: the claim the compiler upgraded.
func (h *harness) edgeProvenance() []string {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT e.kind, e.confidence, e.source, e.prior_confidence, e.prior_source,
		       s.fqn || '@' || sf.path, d.fqn || '@' || df.path
		  FROM edges_v e
		  JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
		  JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
		 WHERE e.index_run_id = ?`, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var k, c, src, pc, ps, s, d string
		if err := rows.Scan(&k, &c, &src, &pc, &ps, &s, &d); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, k+" "+c+" "+src+" prior="+pc+"/"+ps+" "+s+" -> "+d)
	}
	slices.Sort(out)
	return out
}

// TestGoCompilerEdgesKeptAreReJudged: under v2 with the type check, an edit
// that leaves a call line unchanged ends in exactly the edges a full index
// with the type check has, prior claims included.
func TestGoCompilerEdgesKeptAreReJudged(t *testing.T) {
	cases := []struct {
		name         string
		tree, edited map[string]string
	}{
		{
			name: "package clause edited, call line shifts",
			tree: map[string]string{
				"go.mod": "module example.com/p\n\ngo 1.22\n",
				"a.go":   "package p\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n",
			},
			edited: map[string]string{
				"go.mod": "module example.com/p\n\ngo 1.22\n",
				"a.go":   "package p // edited\n\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n",
			},
		},
		{
			name: "the call line is unchanged but binds differently",
			tree: map[string]string{
				"go.mod":    "module example.com/p\n\ngo 1.22\n",
				"p/d.go":    "package p\n\ntype Deeper struct{}\n\nfunc (Deeper) Run() string { return \"deeper\" }\n",
				"p/o.go":    "package p\n\ntype Other struct{}\n\nfunc (Other) Run() string { return \"other\" }\n",
				"p/w.go":    "package p\n\ntype W struct{ Deeper }\n\ntype V struct{ Other }\n",
				"p/call.go": "package p\n\nfunc Caller(w W) string {\n\treturn w.Run()\n}\n",
			},
			edited: map[string]string{
				"go.mod":    "module example.com/p\n\ngo 1.22\n",
				"p/d.go":    "package p\n\ntype Deeper struct{}\n\nfunc (Deeper) Run() string { return \"deeper\" }\n",
				"p/o.go":    "package p\n\ntype Other struct{}\n\nfunc (Other) Run() string { return \"other\" }\n",
				"p/w.go":    "package p\n\ntype W struct{ Deeper }\n\ntype V struct{ Other }\n",
				"p/call.go": "package p\n\nfunc Caller(w V) string {\n\treturn w.Run()\n}\n",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			full := newHarness(t, tc.edited)
			full.fullResolve(true)
			wantEdges, wantProv := full.edgeSet(), full.edgeProvenance()
			exact := false
			for _, e := range wantEdges {
				exact = exact || strings.Contains(e, " exact ")
			}
			if !exact {
				t.Skip("the Go type check proved no edge here (no Go toolchain?)")
			}

			inc := newHarness(t, tc.tree)
			inc.fullResolve(true)
			for p, body := range tc.edited {
				if tc.tree[p] != body {
					inc.write(p, body)
				}
			}
			changes, err := Diff(ctx, inc.reg, inc.runID, inc.walker, harnessBuild)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Incremental(ctx, inc.reg, inc.runID, inc.walker, changes,
				IncrementalOptions{Resolve: true, Engine: EngineV2, Root: inc.root}); err != nil {
				t.Fatal(err)
			}
			diffEdges(t, "v2 with kept compiler edges", inc.edgeSet(), wantEdges)
			diffEdges(t, "v2 with kept compiler edges (provenance)", inc.edgeProvenance(), wantProv)
		})
	}
}
