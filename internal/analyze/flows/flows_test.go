package flows

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

type fake struct {
	entries []Node
	nodes   map[int64]Node
	edges   []model.Edge
}

func (f fake) EntryPoints(context.Context) ([]Node, error) { return f.entries, nil }
func (f fake) Nodes(_ context.Context, ids []int64) (map[int64]Node, error) {
	out := map[int64]Node{}
	for _, id := range ids {
		if n, ok := f.nodes[id]; ok {
			out[id] = n
		}
	}
	return out, nil
}
func (f fake) CallsFrom(_ context.Context, ids []int64) ([]model.Edge, error) {
	var out []model.Edge
	for _, e := range f.edges {
		for _, id := range ids {
			if e.SrcID == id {
				out = append(out, e)
			}
		}
	}
	return out, nil
}

func call(src, dst int64, c model.Confidence) model.Edge {
	return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: c}
}

func TestFlowsFromRoute(t *testing.T) {
	n := func(id int64, name, file string) Node { return Node{ID: id, Name: name, File: file, Line: 1} }
	g := fake{
		entries: []Node{n(1, "handleOrder", "api/h.go")},
		nodes: map[int64]Node{
			1: n(1, "handleOrder", "api/h.go"), 2: n(2, "Create", "billing/b.go"),
			3: n(3, "Charge", "billing/c.go"), 4: n(4, "Audit", "audit/a.go"), 5: n(5, "guess", "x/x.go"),
		},
		edges: []model.Edge{
			call(1, 2, model.ConfidenceExact), call(1, 4, model.ConfidenceHigh),
			call(1, 5, model.ConfidenceLow), call(2, 3, model.ConfidenceHigh),
		},
	}
	rep, err := Walk(context.Background(), g, Options{CommunityOf: map[string]string{
		"api/h.go": "api", "billing/b.go": "billing", "billing/c.go": "billing", "audit/a.go": "audit",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Flows) != 1 {
		t.Fatalf("flows = %d", len(rep.Flows))
	}
	f := rep.Flows[0]
	if f.Steps != 3 || f.Truncated {
		t.Fatalf("steps=%d truncated=%v, want 3 steps not truncated", f.Steps, f.Truncated)
	}
	if f.Unresolved != 1 {
		t.Errorf("unresolved = %d, want the low edge counted", f.Unresolved)
	}
	// Walk order is Create, Charge (depth first), then Audit; billing groups first.
	if len(f.Groups) != 2 || f.Groups[0].Community != "billing" || len(f.Groups[0].Steps) != 2 ||
		f.Groups[0].Steps[0].Name != "Create" || f.Groups[0].Steps[1].Name != "Charge" ||
		f.Groups[1].Community != "audit" {
		t.Fatalf("groups = %+v", f.Groups)
	}
}

func TestFlowsTruncatedMarked(t *testing.T) {
	g := fake{nodes: map[int64]Node{}}
	for i := int64(1); i <= 12; i++ {
		g.nodes[i] = Node{ID: i, Name: fmt.Sprintf("f%d", i), File: "a.go", Line: 1}
		if i < 12 {
			g.edges = append(g.edges, call(i, i+1, model.ConfidenceHigh))
		}
	}
	g.entries = []Node{g.nodes[1]}
	rep, err := Walk(context.Background(), g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	f := rep.Flows[0]
	if !f.Truncated || f.Steps != 8 {
		t.Fatalf("truncated=%v steps=%d, want truncated at 8 steps", f.Truncated, f.Steps)
	}
	last := f.Groups[0].Steps[len(f.Groups[0].Steps)-1]
	if !last.Truncated || last.Depth != 8 {
		t.Fatalf("last step = %+v, want truncated at depth 8", last)
	}
	// A chain that ends exactly at the bound is whole.
	g.edges = g.edges[:7] // f1..f8
	rep, _ = Walk(context.Background(), g, Options{})
	if rep.Flows[0].Truncated {
		t.Fatal("a flow that ends at the bound was marked truncated")
	}
}
