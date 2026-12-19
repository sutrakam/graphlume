package registry

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// LoadSymbolIndexFiles reads, for the files named, the entries
// LoadSymbolIndex reads for them, keyed the same way, and nothing of the
// other files: a held symbol index patched with it matches a fresh load.
func TestLoadSymbolIndexFilesIsLoadSymbolIndexForThoseFiles(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		path := fmt.Sprintf("pkg/f%d.go", i)
		syms := []model.Symbol{
			{ID: -1, Kind: model.KindFunction, Name: fmt.Sprintf("Do%d", i), FQN: path + ":Do", Range: model.Range{Start: model.Position{Line: 1}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
			{ID: -2, Kind: model.KindFunction, Name: "Close", FQN: path + ":Close", Range: model.Range{Start: model.Position{Line: 5}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
		}
		if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: path, Language: "go", ContentHash: path, ParseStatus: "ok"}, syms, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	files, err := r.Files(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	pick := map[int64]bool{files[1].ID: true, files[3].ID: true}
	whole, err := r.LoadSymbolIndex(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]SymbolIndexEntry{}
	for name, es := range whole {
		for _, e := range es {
			if pick[e.FileID] {
				want[name] = append(want[name], e)
			}
		}
	}
	got, err := r.LoadSymbolIndexFiles(ctx, run.ID, []int64{files[1].ID, files[3].ID})
	if err != nil {
		t.Fatal(err)
	}
	norm := func(m map[string][]SymbolIndexEntry) {
		for _, es := range m {
			sort.Slice(es, func(i, j int) bool { return es[i].ID < es[j].ID })
		}
	}
	norm(want)
	norm(got)
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("entries of two files:\n got %+v\nwant %+v", got, want)
	}
	if none, err := r.LoadSymbolIndexFiles(ctx, run.ID, nil); err != nil || len(none) != 0 {
		t.Fatalf("no files read %v, %v; want nothing", none, err)
	}
}
