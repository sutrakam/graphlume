package registry

import (
	"context"
	"fmt"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestFileSymbolsOrderIsTotal: two definitions that start and end on the same
// line were ordered by nothing, so the order was whatever the sorter left,
// which changes with the number of rows it sorts and the order they were
// written in. The resolver attributes a call to the last definition that holds
// its line, so that order chose the caller.
func TestFileSymbolsOrderIsTotal(t *testing.T) {
	ctx := context.Background()
	// Local holds Add on one line; `aws` is a symbol with no columns over the
	// same line as provider.aws.
	tied := []model.Symbol{
		{Kind: "method", Name: "Local", FQN: "f:Local", Range: model.Range{Start: model.Position{Line: 5, Col: 4}, End: model.Position{Line: 5, Col: 118}}},
		{Kind: "function", Name: "Add", FQN: "f:Local.Add", Range: model.Range{Start: model.Position{Line: 5, Col: 19}, End: model.Position{Line: 5, Col: 50}}},
		{Kind: "deployment_unit", Name: "aws", FQN: "unit:f#aws", Range: model.Range{Start: model.Position{Line: 9}, End: model.Position{Line: 9}}},
		{Kind: "package", Name: "provider.aws", FQN: "f:provider.aws", Range: model.Range{Start: model.Position{Line: 9}, End: model.Position{Line: 9, Col: 38}}},
	}
	want := "provider.aws,aws|Local,Add"
	for _, reversed := range []bool{false, true} {
		for others := 0; others < 40; others++ {
			r, _ := newTestRegistry(t)
			run, err := r.BeginRun(ctx, "fast", "")
			if err != nil {
				t.Fatal(err)
			}
			w, err := r.NewWriter(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			fid, err := w.AddFile(ctx, &model.File{Path: "f", Language: "c_sharp", ContentHash: "h", ParseStatus: "ok"})
			if err != nil {
				t.Fatal(err)
			}
			syms := append([]model.Symbol(nil), tied...)
			if reversed {
				for i, j := 0, len(syms)-1; i < j; i, j = i+1, j-1 {
					syms[i], syms[j] = syms[j], syms[i]
				}
			}
			for i := 0; i < others; i++ {
				syms = append(syms, model.Symbol{Kind: "function", Name: fmt.Sprintf("o%d", i), FQN: fmt.Sprintf("f:o%d", i),
					Range: model.Range{Start: model.Position{Line: 20 + i}, End: model.Position{Line: 20 + i, Col: 9}}})
			}
			for i := range syms {
				s := syms[i]
				s.FileID = fid
				s.Confidence = model.ConfidenceHigh
				s.Source = model.SourceSourceCode
				if _, err := w.AddSymbol(ctx, &s); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			got, err := r.FileSymbols(ctx, fid)
			if err != nil {
				t.Fatal(err)
			}
			var at5, at9 string
			for _, s := range got {
				switch s.StartLine {
				case 5:
					at5 += "," + s.Name
				case 9:
					at9 += "," + s.Name
				}
			}
			if at5 == "" || at9 == "" {
				t.Fatalf("symbols not read back: %+v", got)
			}
			if order := at9[1:] + "|" + at5[1:]; order != want {
				t.Fatalf("written reversed=%v with %d other symbols: order %q, want %q", reversed, others, order, want)
			}
		}
	}
}
