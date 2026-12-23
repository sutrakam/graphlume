package check

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/architecture"
	"github.com/sutrakam/graphlume/internal/policy"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// plainRegistry hides the integer read (DependencyEdgeRefs, FilePaths and
// SymbolNames), so loadDepGraph takes the general path.
type plainRegistry struct{ r *registry.Registry }

func (p plainRegistry) Files(ctx context.Context, id int64) ([]model.File, error) {
	return p.r.Files(ctx, id)
}
func (p plainRegistry) Symbols(ctx context.Context, id int64) ([]model.Symbol, error) {
	return p.r.Symbols(ctx, id)
}
func (p plainRegistry) Edges(ctx context.Context, id int64) ([]model.Edge, error) {
	return p.r.Edges(ctx, id)
}
func (p plainRegistry) DeprecatedSymbols(ctx context.Context, id int64) ([]model.Symbol, error) {
	return p.r.DeprecatedSymbols(ctx, id)
}
func (p plainRegistry) EdgeRowsInto(ctx context.Context, id int64, dst []int64) ([]model.Edge, error) {
	return p.r.EdgeRowsInto(ctx, id, dst)
}
func (p plainRegistry) SymbolRowsByIDs(ctx context.Context, id int64, ids []int64) ([]model.Symbol, error) {
	return p.r.SymbolRowsByIDs(ctx, id, ids)
}
func (p plainRegistry) TopLevelEdges(ctx context.Context, id int64) ([]registry.TopLevelEdge, error) {
	return p.r.TopLevelEdges(ctx, id)
}

var _ architecture.TopLevelSource = plainRegistry{}

// The integer read of the dependency graph (edges as ids, paths once, names
// only for what a rule reports) and the general read build the same graph,
// top-level edges included.
func TestJoinedDependencyGraphMatchesTheGeneralRead(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, f := range []struct{ path, sym string }{{"a/x.go", "A"}, {"b/y.go", "B"}, {"c/z.py", "C"}} {
		fid, err := w.AddFile(ctx, &model.File{Path: f.path, Language: "go", ContentHash: f.path})
		if err != nil {
			t.Fatal(err)
		}
		sid, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: f.sym, FQN: f.sym,
			Range: model.Range{Start: model.Position{Line: 4}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		ids[f.sym] = sid
		if f.path == "c/z.py" {
			top, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFile, Name: registry.FileCallerName(f.path),
				FQN: registry.FileCallerFQN(f.path), Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			ids["top"] = top
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	edge := func(src, dst int64, kind model.EdgeKind, file string, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: kind, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: line}}, Source: model.SourceSourceCode}}
	}
	if _, err := reg.AddResolvedEdges(ctx, run.ID, []model.Edge{
		edge(ids["A"], ids["B"], model.EdgeCalls, "a/x.go", 5),
		edge(ids["B"], ids["A"], model.EdgeImports, "", 0),
		edge(ids["top"], ids["A"], model.EdgeCalls, "c/z.py", 1),
		edge(ids["A"], ids["C"], model.EdgeReads, "a/x.go", 6), // not a dependency kind
	}); err != nil {
		t.Fatal(err)
	}

	joined, err := loadDepGraph(ctx, reg, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := loadDepGraph(ctx, plainRegistry{reg}, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	type flat struct {
		src, dst, kind, srcName, dstName, srcFile, dstFile, srcDir, dstDir, path string
		line, srcLine                                                            int
	}
	norm := func(g *depGraph) []flat {
		all := make([]*depEdge, len(g.edges))
		for i := range g.edges {
			all[i] = &g.edges[i]
		}
		if err := g.needNames(all); err != nil {
			t.Fatal(err)
		}
		var out []flat
		for i := range g.edges {
			e := &g.edges[i]
			out = append(out, flat{string(e.Confidence), "", string(e.Kind), g.srcNameOf(e), g.dstNameOf(e),
				g.files[e.srcFile], g.files[e.dstFile], g.dirs[e.srcDir], g.dirs[e.dstDir], e.path, e.line, e.srcLine})
		}
		sort.Slice(out, func(i, j int) bool {
			return out[i].path+out[i].srcName+out[i].kind < out[j].path+out[j].srcName+out[j].kind
		})
		return out
	}
	if a, b := norm(joined), norm(plain); !reflect.DeepEqual(a, b) || len(a) != 3 {
		t.Fatalf("joined read:\n%+v\ngeneral read:\n%+v", a, b)
	}

	// The rules that name what they report, with names read on demand, say
	// exactly what they say from the general read.
	p := policy.Policy{
		MaxOutDegree: &policy.MaxOutDegree{Limit: 0},
		ForbidEdge:   []policy.ForbidEdge{{Name: "anything", From: "**", To: "**"}},
	}
	fromJoined, err := Evaluate(ctx, Env{Policy: p, Reg: reg, RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	fromPlain, err := Evaluate(ctx, Env{Policy: p, Reg: plainRegistry{reg}, RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fromJoined.Violations, fromPlain.Violations) || len(fromJoined.Violations) != 6 {
		t.Fatalf("joined read:\n%+v\ngeneral read:\n%+v", fromJoined.Violations, fromPlain.Violations)
	}
}

// A symbol that a rule reports but the name lookup no longer finds (the index
// changed during the check) is an error, not an empty name in the message.
func TestNeedNamesFailsOnASymbolThatVanished(t *testing.T) {
	var asked []int64
	g := &depGraph{
		edges: []depEdge{{SrcID: 1, DstID: 2}, {SrcID: 3, DstID: 4, srcTop: true}},
		lookup: func(ids []int64) (map[int64]string, error) {
			asked = append(asked, ids...)
			return map[int64]string{1: "A", 4: "D"}, nil // 2 vanished
		},
	}
	es := []*depEdge{&g.edges[0], &g.edges[1]}
	err := g.needNames(es)
	if err == nil {
		t.Fatalf("no error; names: %v", g.names)
	}
	if want := "symbol 2 is no longer in the index; it changed during the check"; err.Error() != want {
		t.Errorf("error: %q, want %q", err, want)
	}
	if !reflect.DeepEqual(asked, []int64{1, 2, 4}) {
		t.Errorf("asked for %v; a top-level source is named by its path, not looked up", asked)
	}
}
