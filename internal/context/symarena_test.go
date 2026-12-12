package context

import (
	"context"
	"testing"
	"unsafe"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The catalogue and the capability symbol index describe the same symbols.
// Built for the same run they must hold one copy of each name, qualified name
// and path between them, not one each.
func TestCatalogueAndIndexShareArena(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	ctx := context.Background()
	cat, err := loadCatalogue(ctx, reg, runID)
	if err != nil {
		t.Fatalf("load catalogue: %v", err)
	}
	idx, err := capability.NewDeps(reg, g).SymbolIndex(ctx, runID)
	if err != nil {
		t.Fatalf("symbol index: %v", err)
	}
	same := func(a, b string) bool { return unsafe.StringData(a) == unsafe.StringData(b) }
	checked := 0
	for _, id := range cat.order {
		s := cat.symbols[id]
		is, ok := idx.Lookup(id)
		if !ok {
			continue
		}
		checked++
		if !same(s.Name, is.Name) {
			t.Errorf("symbol %d: name %q held twice", id, s.Name)
		}
		if !same(s.FQN, is.FQN) {
			t.Errorf("symbol %d: qualified name %q held twice", id, s.FQN)
		}
		if p := cat.files[s.FileID].Path; !same(p, is.FilePath) {
			t.Errorf("symbol %d: path %q held twice", id, p)
		}
	}
	if checked == 0 {
		t.Fatal("no symbol is in both the catalogue and the index")
	}
}

// lazyDocRegistry serves a fixed catalogue and counts doc reads.
type lazyDocRegistry struct {
	Registry
	files    []model.File
	symbols  []model.Symbol
	docReads int
}

func (r *lazyDocRegistry) Files(context.Context, int64) ([]model.File, error) { return r.files, nil }
func (r *lazyDocRegistry) Symbols(context.Context, int64) ([]model.Symbol, error) {
	return r.symbols, nil
}
func (r *lazyDocRegistry) SymbolDoc(_ context.Context, id int64) (string, error) {
	r.docReads++
	for _, s := range r.symbols {
		if s.ID == id {
			return s.Doc, nil
		}
	}
	return "", nil
}

// A symbol's doc comment is read only for the few items a pack shows it on,
// so the catalogue does not hold every doc comment of the run.
func TestDocLoadedLazily(t *testing.T) {
	reg := &lazyDocRegistry{
		files: []model.File{{ID: 1, Path: "svc/order.go", Language: "go"}},
		symbols: []model.Symbol{
			{ID: 10, FileID: 1, Kind: model.KindFunction, Name: "Place", FQN: "svc/order.go:Place", Doc: "Place books an order."},
			{ID: 11, FileID: 1, Kind: model.KindFunction, Name: "Cancel", FQN: "svc/order.go:Cancel", Doc: "Cancel drops an order."},
		},
	}
	ctx := context.Background()
	cat, err := loadCatalogue(ctx, reg, 1)
	if err != nil {
		t.Fatalf("load catalogue: %v", err)
	}
	for id, s := range cat.symbols {
		if s.Doc != "" {
			t.Errorf("symbol %d: catalogue holds its doc %q", id, s.Doc)
		}
	}
	if reg.docReads != 0 {
		t.Fatalf("loading read %d docs, want 0", reg.docReads)
	}
	if got := cat.doc(ctx, 11); got != "Cancel drops an order." {
		t.Errorf("doc(11) = %q", got)
	}
	if reg.docReads != 1 {
		t.Errorf("doc reads = %d, want 1", reg.docReads)
	}
}
