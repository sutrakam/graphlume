package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestSCIPKeysSurviveAReplacement(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	syms := []model.Symbol{inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordSCIPKeys(ctx, run.ID, []SCIPKey{{Symbol: "go p Save().", SymbolID: syms[0].ID}}); err != nil {
		t.Fatal(err)
	}
	// v1 replacement: new row, new id, same key.
	moved := []model.Symbol{inplaceSym(-1, model.KindFunction, "Save", 13, 15, 1)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, moved, nil); err != nil {
		t.Fatal(err)
	}
	got, err := r.SCIPKeyLookup(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got["go p Save()."] != moved[0].ID {
		t.Errorf("lookup = %v, want go p Save(). -> %d", got, moved[0].ID)
	}
}
