package registry

import (
	"context"
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestReadsForDeprecatedMatchTheWholeRunReads: the reads that stand in for
// Symbols and Edges return the rows of those, for the symbols asked for.
func TestReadsForDeprecatedMatchTheWholeRunReads(t *testing.T) {
	ctx := context.Background()
	r, runID, files := resetFixture(t)
	if _, err := r.db.ExecWrite(ctx, `UPDATE symbols SET flags = flags | ? WHERE name = 'Y' AND file_id <> ?`,
		model.SymbolFlagDeprecated, files["c.go"]); err != nil {
		t.Fatal(err)
	}
	syms, err := r.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	edges, err := r.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var wantSyms []model.Symbol
	var ids []int64
	into := map[int64][]model.Edge{}
	for _, s := range syms {
		if s.Deprecated {
			wantSyms, ids = append(wantSyms, s), append(ids, s.ID)
			for _, e := range edges {
				if e.DstID == s.ID {
					into[s.ID] = append(into[s.ID], e)
				}
			}
		}
	}
	got, err := r.DeprecatedSymbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !reflect.DeepEqual(got, wantSyms) {
		t.Errorf("DeprecatedSymbols = %+v, want %+v", got, wantSyms)
	}
	if rows, err := r.SymbolRowsByIDs(ctx, runID, ids); err != nil || !reflect.DeepEqual(rows, wantSyms) {
		t.Errorf("SymbolRowsByIDs = %+v, %v, want %+v", rows, err, wantSyms)
	}
	gotEdges, err := r.EdgeRowsInto(ctx, runID, ids)
	if err != nil {
		t.Fatal(err)
	}
	gotInto := map[int64][]model.Edge{}
	for _, e := range gotEdges {
		gotInto[e.DstID] = append(gotInto[e.DstID], e)
	}
	if len(gotEdges) == 0 || !reflect.DeepEqual(gotInto, into) {
		t.Errorf("EdgeRowsInto = %+v, want %+v", gotInto, into)
	}
}
