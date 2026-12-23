package deprecated

import (
	"context"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

type fake struct {
	files []model.File
	syms  []model.Symbol
	edges []model.Edge
}

func (f fake) Files(context.Context, int64) ([]model.File, error) { return f.files, nil }

func (f fake) DeprecatedSymbols(context.Context, int64) (out []model.Symbol, _ error) {
	for _, s := range f.syms {
		if s.Deprecated {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f fake) EdgeRowsInto(_ context.Context, _ int64, dst []int64) (out []model.Edge, _ error) {
	for _, e := range f.edges {
		if slices.Contains(dst, e.DstID) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f fake) SymbolRowsByIDs(_ context.Context, _ int64, ids []int64) (out []model.Symbol, _ error) {
	for _, s := range f.syms {
		if slices.Contains(ids, s.ID) {
			out = append(out, s)
		}
	}
	return out, nil
}

func call(src, dst int64, c model.Confidence, file string, line int) model.Edge {
	return model.Edge{SrcID: src, DstID: dst, Kind: "CALLS", Confidence: c,
		Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: line}}}}
}

func fixture() fake {
	sym := func(id, file int64, name string, dep bool) model.Symbol {
		return model.Symbol{ID: id, FileID: file, Name: name, FQN: name, Kind: "function", Deprecated: dep,
			Range: model.Range{Start: model.Position{Line: 3}}}
	}
	return fake{
		files: []model.File{{ID: 1, Path: "lib/old.go"}, {ID: 2, Path: "app/a.go"}, {ID: 3, Path: "app/b.go"}},
		syms: []model.Symbol{sym(1, 1, "Old", true), sym(2, 1, "Fresh", false),
			sym(3, 2, "UseOld", false), sym(4, 3, "AlsoOld", false), sym(5, 3, "OldCaller", true)},
		edges: []model.Edge{
			call(3, 1, model.ConfidenceHigh, "app/a.go", 10),
			call(4, 1, model.ConfidenceLow, "app/b.go", 7),
			call(5, 1, model.ConfidenceHigh, "app/b.go", 20), // caller itself deprecated: left out
			call(3, 2, model.ConfidenceHigh, "app/a.go", 11), // callee not deprecated
		},
	}
}

func TestDeprecatedReportCallers(t *testing.T) {
	rep, err := Find(context.Background(), fixture(), 1, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Deprecated != 2 || len(rep.Entries) != 2 {
		t.Fatalf("deprecated = %d, entries = %d, want 2, 2", rep.Deprecated, len(rep.Entries))
	}
	old := rep.Entries[0]
	if old.Name != "Old" || len(old.Callers) != 2 {
		t.Fatalf("first entry = %s with %d callers, want Old with 2", old.Name, len(old.Callers))
	}
	if old.ByTier["high"] != 1 || old.ByTier["low"] != 1 || rep.ByTier["high"] != 1 || rep.Callers != 2 {
		t.Errorf("tiers = %v / %v, callers %d", old.ByTier, rep.ByTier, rep.Callers)
	}
	if old.Callers[0].Path != "app/a.go" || old.Callers[0].Line != 10 || old.Callers[0].Name != "UseOld" {
		t.Errorf("caller = %+v", old.Callers[0])
	}
	if rep.Limits == "" {
		t.Error("report carries no limits")
	}
	strong, _ := Find(context.Background(), fixture(), 1, Options{MinConfidence: model.ConfidenceHigh})
	if strong.Callers != 1 {
		t.Errorf("callers at high floor = %d, want 1", strong.Callers)
	}
	under, _ := Find(context.Background(), fixture(), 1, Options{Path: "app/"})
	if under.Deprecated != 1 || under.Entries[0].Name != "OldCaller" {
		t.Errorf("path filter kept %+v", under.Entries)
	}
}
