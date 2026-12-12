package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestTypeArgsAtReadsTheReferenceBehindAnEdge pins the read GX11's query-time
// dispatch makes: the generic arguments recorded on the reference at an
// edge's evidence site, with unknown kept distinct from any value.
func TestTypeArgsAtReadsTheReferenceBehindAnEdge(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run, err := r.BeginRun(ctx, "auto", "rev1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	fid, err := w.AddFile(ctx, &model.File{Path: "Repo.java", Language: "java", ContentHash: "h", ParseStatus: "ok"})
	if err != nil {
		t.Fatalf("add file: %v", err)
	}
	for _, ref := range []Reference{
		{Name: "Repo", Kind: "reference.implementation", Line: 1, Col: 30, TypeArgs: "Order"},
		{Name: "Closeable", Kind: "reference.implementation", Line: 1, Col: 42},
		{Name: "save", Kind: "reference.call", Line: 3, Col: 10, TypeArgs: "User", Receiver: "Repo", ReceiverKind: "type"},
		{Name: "save", Kind: "reference.call", Line: 5, Col: 10},
		{Name: "save", Kind: "reference.call", Line: 7, Col: 4, TypeArgs: "User"},
		{Name: "save", Kind: "reference.call", Line: 7, Col: 20, TypeArgs: "Order"},
		// `class W implements Wrapper<String>`: the clause on the line names
		// another supertype than the one asked about.
		{Name: "Wrapper", Kind: "reference.implementation", Line: 11, Col: 20, TypeArgs: "String"},
	} {
		if err := w.AddReference(ctx, fid, ref); err != nil {
			t.Fatalf("add reference: %v", err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	cases := []struct {
		name      string
		line      int
		names     []string
		supertype bool
		want      string
		known     bool
		receiver  string
	}{
		{"supertype by name", 1, []string{"Repo"}, true, "Order", true, ""},
		{"supertype, no name is unknown", 1, nil, true, "", false, ""},
		{"supertype, only another supertype on the line", 11, []string{"save", "Repo"}, true, "", false, ""},
		{"call with args carries its receiver", 3, []string{"save"}, false, "User", true, "Repo"},
		{"call without args is unknown", 5, []string{"save"}, false, "", false, ""},
		{"two calls on a line that disagree", 7, []string{"save"}, false, "", false, ""},
		{"no reference there", 9, []string{"save"}, false, "", false, ""},
	}
	for _, tc := range cases {
		got, err := r.TypeArgsAt(ctx, run.ID, "Repo.java", tc.line, tc.names, tc.supertype)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Args != tc.want || got.Known != tc.known || got.Receiver != tc.receiver || (tc.known && got.Language != "java") {
			t.Errorf("%s: got %+v, want args %q known %v", tc.name, got, tc.want, tc.known)
		}
	}

	// The batched read answers every call line at once, as the single reads do.
	batch, err := r.TypeArgsAtLines(ctx, run.ID, "Repo.java", []int{3, 5, 7, 9, 3}, []string{"save"}, false)
	if err != nil {
		t.Fatalf("batched read: %v", err)
	}
	if len(batch) != 1 || batch[3].Args != "User" || batch[3].Receiver != "Repo" || !batch[3].Known {
		t.Errorf("batched read = %+v, want only line 3 known (User on Repo)", batch)
	}
}
