package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedTestedSave is one function and one test that calls it, in a Go module.
func seedTestedSave(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	src := model.File{Path: "store/store.go", Language: "go", ContentHash: "s1", ParseStatus: "ok"}
	srcID, _ := w.AddFile(ctx, &src)
	tst := model.File{Path: "store/store_test.go", Language: "go", ContentHash: "s2", ParseStatus: "ok"}
	tstID, _ := w.AddFile(ctx, &tst)
	sym := func(fileID int64, name string) int64 {
		s := model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "store." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	save := sym(srcID, "Save")
	test := sym(tstID, "TestSaveWrites")
	_ = w.Flush(ctx)
	_ = w.Close()
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{{
		SrcID: test, DstID: save, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
		Evidence: model.Evidence{FilePath: tst.Path, Range: model.Range{Start: model.Position{Line: 4}},
			Source: model.SourceSourceCode, Detail: "same package"},
	}})
}

// tests ends with the command that runs what it found, labelled with the
// signal and confidence of the tests it runs.
func TestTestsToolNamesTheRunCommand(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := newGraphTestServerAt(t, root, seedTestedSave)
	text, res := answer(t, sess, "tests", map[string]any{"symbol": "Save"})
	if res.IsError {
		t.Fatalf("tests failed:\n%s", text)
	}
	want := "Run: go test -race ./store -run '^(TestSaveWrites)$' (1 test(s), found by graph, confidence high)"
	if !strings.Contains(text, want) {
		t.Errorf("answer does not carry %q:\n%s", want, text)
	}
}
