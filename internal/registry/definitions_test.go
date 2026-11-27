package registry

import (
	"context"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestDefinitionsInFilesMatchesSymbols: the per-file read returns each named
// file's content hash and exactly the symbols Symbols lists for it, in the
// same order, and leaves out a path the run does not hold. A file with no
// symbols is still present, so a caller can tell "indexed, defines nothing"
// from "not indexed".
func TestDefinitionsInFilesMatchesSymbols(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	writeContent(t, r, run.ID, []fileSpec{
		{path: "a.go", lang: "go", hash: "ha", syms: []symSpec{
			{fqn: "m.B", name: "B", line: 9, kind: model.KindFunction},
			{fqn: "m.A", name: "A", line: 3, kind: model.KindFunction},
		}},
		{path: "b.go", lang: "go", hash: "hb", syms: []symSpec{{fqn: "m.C", name: "C", line: 2, kind: model.KindFunction}}},
		{path: "empty.go", lang: "go", hash: "he"},
	}, nil)

	got, err := r.DefinitionsInFiles(ctx, run.ID, []string{"a.go", "empty.go", "gone.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["gone.go"] != nil {
		t.Fatalf("files = %v, want a.go and empty.go only", got)
	}
	if got["a.go"].File.ContentHash != "ha" || got["empty.go"].File.ContentHash != "he" || len(got["empty.go"].Symbols) != 0 {
		t.Fatalf("a.go %+v, empty.go %+v", got["a.go"].File, got["empty.go"])
	}
	all, err := r.Symbols(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var want []model.Symbol
	for _, s := range all {
		if s.FileID == got["a.go"].File.ID {
			want = append(want, s)
		}
	}
	if len(want) != 2 || !reflect.DeepEqual(got["a.go"].Symbols, want) {
		t.Fatalf("a.go symbols:\n got %+v\nwant %+v", got["a.go"].Symbols, want)
	}
}
