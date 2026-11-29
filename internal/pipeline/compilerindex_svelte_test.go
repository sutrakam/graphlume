package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// repoWithComponent writes a TypeScript project with one Svelte component,
// src/C.svelte, and a committed index of a.ts and the component.
func repoWithComponent(t *testing.T, component string) (string, *registry.Registry, int64) {
	t.Helper()
	root := t.TempDir()
	for p, content := range map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n", "src/C.svelte": component} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := []model.File{
		{Path: "a.ts", Language: "typescript", ContentHash: "v1"},
		{Path: "src/C.svelte", Language: "svelte", ContentHash: "s1"},
	}
	// hello in a.ts and x in the component, on the lines (1-based) where the
	// fake scip-typescript defines them.
	syms := []model.Symbol{
		{Kind: model.KindFunction, Name: "hello", FQN: "a.ts:hello", Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 3}}},
		{Kind: model.KindVariable, Name: "x", FQN: "src/C.svelte:x", Range: model.Range{Start: model.Position{Line: 2}, End: model.Position{Line: 2}}},
	}
	for i := range files {
		fid, err := w.AddFile(ctx, &files[i])
		if err != nil {
			t.Fatal(err)
		}
		syms[i].FileID, syms[i].Confidence, syms[i].Source = fid, model.ConfidenceHigh, model.SourceSourceCode
		if _, err := w.AddSymbol(ctx, &syms[i]); err != nil {
			t.Fatal(err)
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
	return root, reg, run.ID
}

func TestCompilerIndexersKeepNoSvelteMirrorInTheIndex(t *testing.T) {
	// No svelte2tsx under this HOME: the component gets the <script>-only
	// mirror, whose name must still never reach the index.
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	root, reg, runID := repoWithComponent(t, "<script lang=\"ts\">\nlet x = 1;\n</script>\n<p>{x}</p>\n")
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}, svelteMirror: true}
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake})
	if out.Err != nil || len(out.Steps) != 1 || !out.Steps[0].Ran || out.Steps[0].Skipped != "" {
		t.Fatalf("steps %+v, err %v: want one run, imported", out.Steps, out.Err)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "C.svelte.ts")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the mirror is still in the repository: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".graphlume", "scip", "typescript.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(".svelte.ts")) {
		t.Error("the kept index names the mirror")
	}
	var idx scippb.Index
	if err := proto.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	var doc *scippb.Document
	for _, d := range idx.GetDocuments() {
		if d.GetRelativePath() == "src/C.svelte" {
			doc = d
		}
	}
	if doc == nil || len(doc.GetOccurrences()) != 1 {
		t.Fatalf("documents %v: want src/C.svelte with its one occurrence", idx.GetDocuments())
	}
	if r, _ := doc.GetOccurrences()[0].SourceRange(); r.Start.Line != 1 || r.Start.Character != 4 || r.End.Character != 5 {
		t.Errorf("x at %v, want line 1 columns 4-5", r)
	}
	if notes := strings.Join(out.Steps[0].Notes, "\n"); !strings.Contains(notes, "1 Svelte component read as its <script> blocks only") {
		t.Errorf("notes %q: want how the component was read", notes)
	}
	// Nor the graph the index was imported into: no file, symbol or edge
	// names a mirror, in any field.
	if out.ImportedInto == 0 || out.Imported() != 1 {
		t.Fatalf("imported %d indexes into run %d (%v): want the one index imported", out.Imported(), out.ImportedInto, out.Steps[0].Err)
	}
	if imp := out.Steps[0].Import; imp.SymbolsMatched != 2 || out.Proof.Files != 2 {
		t.Errorf("import %+v, proof %+v: want hello and the component's x matched, both files covered", imp, out.Proof)
	}
	gotFiles, err := reg.Files(ctx, out.ImportedInto)
	if err != nil {
		t.Fatal(err)
	}
	syms, err := reg.Symbols(ctx, out.ImportedInto)
	if err != nil {
		t.Fatal(err)
	}
	edges, err := reg.Edges(ctx, out.ImportedInto)
	if err != nil {
		t.Fatal(err)
	}
	for what, v := range map[string]any{"files": gotFiles, "symbols": syms, "edges": edges} {
		if s := fmt.Sprintf("%+v", v); strings.Contains(s, ".svelte.ts") {
			t.Errorf("the graph's %s name a mirror: %s", what, s)
		}
	}
}
