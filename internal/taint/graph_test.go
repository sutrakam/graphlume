package taint

import (
	"context"
	"sort"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// index is an in-memory Graph: the whole index as slices, answered the way
// the registry answers (definitions in id order, edges by source,
// destination and kind), so input order never shows through.
type index struct {
	Symbols  []model.Symbol
	Edges    []model.Edge
	FilePath map[int64]string
	// Sites are call sites named like a sink or a dynamic call.
	Sites []CallSite
	// reads counts the definitions and edges handed out, by the method.
	reads map[string]int
}

func (x *index) count(method string, n int) {
	if x.reads == nil {
		x.reads = map[string]int{}
	}
	x.reads[method] += n
}

func (x *index) def(s model.Symbol) Definition {
	return Definition{Symbol: s, File: x.FilePath[s.FileID]}
}

func (x *index) defsWhere(method string, keep func(model.Symbol) bool) []Definition {
	var out []Definition
	for _, s := range x.Symbols {
		if keep(s) {
			out = append(out, x.def(s))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	x.count(method, len(out))
	return out
}

func (x *index) ExposedDefinitions(context.Context) ([]int64, error) {
	var out []int64
	for _, e := range x.Edges {
		if e.Kind == model.EdgeExposes {
			out = append(out, e.DstID)
		}
	}
	x.count("ExposedDefinitions", len(out))
	return sortedUniqueIDs(out), nil
}

func (x *index) DefinitionsNamed(_ context.Context, name string) ([]Definition, error) {
	return x.defsWhere("DefinitionsNamed", func(s model.Symbol) bool { return s.Name == name }), nil
}

func (x *index) Definitions(_ context.Context, ids []int64) ([]Definition, error) {
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	return x.defsWhere("Definitions", func(s model.Symbol) bool { return want[s.ID] }), nil
}

func (x *index) DefinitionsIn(_ context.Context, files []string) ([]Definition, error) {
	want := map[string]bool{}
	for _, f := range files {
		want[f] = true
	}
	return x.defsWhere("DefinitionsIn", func(s model.Symbol) bool { return want[x.FilePath[s.FileID]] }), nil
}

func (x *index) edgesWhere(method string, ids []int64, kinds []model.EdgeKind, end func(model.Edge) int64) []model.Edge {
	want, kind := map[int64]bool{}, map[model.EdgeKind]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, k := range kinds {
		kind[k] = true
	}
	var out []model.Edge
	for _, e := range x.Edges {
		if want[end(e)] && kind[e.Kind] {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.SrcID != b.SrcID {
			return a.SrcID < b.SrcID
		}
		if a.DstID != b.DstID {
			return a.DstID < b.DstID
		}
		return a.Kind < b.Kind
	})
	x.count(method, len(out))
	return out
}

func (x *index) EdgesFrom(_ context.Context, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error) {
	return x.edgesWhere("EdgesFrom", ids, kinds, func(e model.Edge) int64 { return e.SrcID }), nil
}

func (x *index) EdgesInto(_ context.Context, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error) {
	return x.edgesWhere("EdgesInto", ids, kinds, func(e model.Edge) int64 { return e.DstID }), nil
}

func (x *index) CallSitesIn(_ context.Context, files, names []string) ([]CallSite, error) {
	inFile, named := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		inFile[f] = true
	}
	for _, n := range names {
		named[n] = true
	}
	var out []CallSite
	for _, cs := range x.Sites {
		if inFile[cs.File] && named[cs.Name] {
			out = append(out, cs)
		}
	}
	x.count("CallSitesIn", len(out))
	return out, nil
}

// analyze walks the whole of in.
func analyze(t *testing.T, in index, rules []Rule, opts Options) Report {
	t.Helper()
	rep, err := Walk(context.Background(), &in, rules, opts, Scope{})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}
