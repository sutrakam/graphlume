package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedScoped(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	for _, f := range []struct {
		path  string
		syms  map[string]model.EntityKind
		order []string
	}{
		{"billing/a.go", map[string]model.EntityKind{"Charge": model.KindFunction, "Invoice": model.KindClass}, []string{"Charge", "Invoice"}},
		{"billing/b.go", map[string]model.EntityKind{"Refund": model.KindFunction}, []string{"Refund"}},
		{"auth/c.go", map[string]model.EntityKind{"Login": model.KindFunction}, []string{"Login"}},
	} {
		file := model.File{Path: f.path, Language: "go", ContentHash: f.path, ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &file)
		for i, n := range f.order {
			sym := model.Symbol{
				FileID: fid, Kind: f.syms[n], Name: n, FQN: n, Exported: true,
				Range:      model.Range{Start: model.Position{Line: 3 + i*5}, End: model.Position{Line: 5 + i*5}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			}
			_, _ = w.AddSymbol(ctx, &sym)
		}
	}
	_ = w.Flush(ctx)
	_ = w.Close()
}

func TestSymbolListByPackageKind(t *testing.T) {
	sess := newGraphTestServer(t, seedScoped)
	_, res := answer(t, sess, "symbol", map[string]any{"within": "billing/", "kind": "function"})
	if res.IsError {
		t.Fatal("symbol listing failed")
	}
	r := structured(t, res.StructuredContent)
	var names []string
	for _, it := range r.Items {
		names = append(names, it.Name)
	}
	if got := strings.Join(names, ","); got != "Charge,Refund" {
		t.Fatalf("listed %q, want Charge,Refund", got)
	}
	// Paged: a page of one names where the next starts.
	_, res = answer(t, sess, "symbol", map[string]any{"within": "billing/", "offset": 2})
	r = structured(t, res.StructuredContent)
	if len(r.Items) != 1 || r.Items[0].Name != "Refund" {
		t.Fatalf("offset 2 of billing/ = %+v", r.Items)
	}
	// Still refused with nothing to list by.
	_, res = answer(t, sess, "symbol", map[string]any{})
	if !res.IsError {
		t.Fatal("symbol with no name, within or kind must stay an error")
	}
}
