package mcp

import (
	"context"
	"fmt"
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

// seedManyTestedSave is Save with n tests calling it, each with a long name,
// so the command that names them all is far larger than one answer.
func seedManyTestedSave(n int) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		src := model.File{Path: "store/store.go", Language: "go", ContentHash: "s1", ParseStatus: "ok"}
		srcID, _ := w.AddFile(ctx, &src)
		tst := model.File{Path: "store/store_test.go", Language: "go", ContentHash: "s2", ParseStatus: "ok"}
		tstID, _ := w.AddFile(ctx, &tst)
		save := model.Symbol{FileID: srcID, Kind: model.KindFunction, Name: "Save", FQN: "store.Save", Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		saveID, _ := w.AddSymbol(ctx, &save)
		ids := make([]int64, n)
		for i := range n {
			name := fmt.Sprintf("TestSaveWritesTheRecordWhenTheCallerAsksForItInCase%03d", i)
			s := model.Symbol{FileID: tstID, Kind: model.KindFunction, Name: name, FQN: "store." + name, Exported: true,
				Range:      model.Range{Start: model.Position{Line: 10 + 5*i}, End: model.Position{Line: 13 + 5*i}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			ids[i], _ = w.AddSymbol(ctx, &s)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
		edges := make([]model.Edge, 0, n)
		for i, id := range ids {
			edges = append(edges, model.Edge{SrcID: id, DstID: saveID, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{FilePath: tst.Path, Range: model.Range{Start: model.Position{Line: 11 + 5*i}},
					Source: model.SourceSourceCode, Detail: "same package"}})
		}
		_, _ = reg.AddResolvedEdges(ctx, runID, edges)
	}
}

// TestTestsKeepsItsRowsWhenTheRunCommandIsLong: audit C-1 (require_roles on
// the private corpus: 535 tests, 0 rows).
func TestTestsKeepsItsRowsWhenTheRunCommandIsLong(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := newGraphTestServerAt(t, root, seedManyTestedSave(500))
	text, res := answer(t, sess, "tests", map[string]any{"symbol": "Save"})
	if res.IsError {
		t.Fatal(text)
	}
	r := wireResponse(t, res)
	if r.Page == nil || r.Page.Total != 500 || r.Page.Returned == 0 || strings.Contains(text, "smaller offset") {
		t.Fatalf("want a first page of 500 tests, got %+v:\n%s", r.Page, firstLines(text, 12))
	}
	if r.TestPlan == nil || len(r.TestPlan.Commands) != 1 || len(r.TestPlan.Commands[0].Tests) != 500 {
		t.Fatalf("test_plan does not carry the whole command: %+v", r.TestPlan)
	}
	for _, n := range r.Notes {
		if strings.HasPrefix(n, "Run: ") && (len(n) > 1024 || !strings.Contains(n, "test_plan.commands[0]")) {
			t.Errorf("run note of %d bytes does not point at test_plan: %.200s", len(n), n)
		}
	}
}
