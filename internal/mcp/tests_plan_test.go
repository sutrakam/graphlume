package mcp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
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
	parallelTest(t)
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
	parallelTest(t)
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
	if r.TestPlan == nil || len(r.TestPlan.Commands) != 1 || r.TestPlan.Commands[0].TestsTotal != 500 {
		t.Fatalf("test_plan does not carry the command: %+v", r.TestPlan)
	}
	// The command names every test; the list beside it only the first ones.
	c := r.TestPlan.Commands[0]
	if n := strings.Count(c.Command, "|") + 1; n != 500 || len(c.Tests) != maxPlanNames {
		t.Errorf("the command names %d tests and lists %d beside it, want 500 and %d", n, len(c.Tests), maxPlanNames)
	}
	for _, n := range r.Notes {
		if strings.HasPrefix(n, "Run: ") && (len(n) > 1024 || !strings.Contains(n, "test_plan.commands[0]")) {
			t.Errorf("run note of %d bytes does not point at test_plan: %.200s", len(n), n)
		}
	}
	if len(text) > 24*1024 {
		t.Errorf("tests answer is %d bytes, want at most 24 KiB", len(text))
	}
}

// TestTestsAndPlanAnswersStayInsideTheInlineBudget: a widely tested symbol
// must not blow the host's inline cap on the default profiles.
func TestTestsAndPlanAnswersStayInsideTheInlineBudget(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := newGraphTestServerAt(t, root, seedManyTestedSave(80))
	for _, tool := range []string{"tests", "plan"} {
		text, res := answer(t, sess, tool, map[string]any{"symbol": "Save"})
		if res.IsError {
			t.Fatalf("%s failed:\n%s", tool, text)
		}
		if len(text) > 24*1024 {
			t.Errorf("%s answer is %d bytes, want at most 24 KiB", tool, len(text))
		}
	}
}

// seedTwoTestedFiles is Save (store/store.go) and Load (store/load.go), each
// called by its own test, plus a third file nothing calls.
func seedTwoTestedFiles(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	add := func(path string) int64 {
		f := model.File{Path: path, Language: "go", ContentHash: path, ParseStatus: "ok"}
		id, _ := w.AddFile(ctx, &f)
		return id
	}
	sym := func(fileID int64, name string, line int) int64 {
		s := model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "store." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 2}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	srcID, loadFile, tstID := add("store/store.go"), add("store/load.go"), add("store/store_test.go")
	save, load := sym(srcID, "Save", 3), sym(loadFile, "Load", 3)
	tSave, tLoad := sym(tstID, "TestSaveWrites", 3), sym(tstID, "TestLoadReads", 10)
	_ = w.Flush(ctx)
	_ = w.Close()
	edge := func(src, dst int64, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "store/store_test.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "same package"}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{edge(tSave, save, 4), edge(tLoad, load, 11)})
}

// TestTestsForChangedFiles: tests takes files=[...] or changed=WORKTREE and
// lists the tests that reach any symbol in them, once each.
func TestTestsForChangedFiles(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := newGraphTestServerAt(t, root, seedTwoTestedFiles)

	text, res := answer(t, sess, "tests", map[string]any{"files": []string{"store/store.go"}, "min_confidence": "high"})
	if res.IsError {
		t.Fatalf("tests failed:\n%s", text)
	}
	if !strings.Contains(text, "TestSaveWrites") || strings.Contains(text, "TestLoadReads") {
		t.Errorf("files=[store/store.go] must list only Save's test:\n%s", text)
	}

	text, _ = answer(t, sess, "tests", map[string]any{"files": []string{"store/store.go", "store/load.go"}, "min_confidence": "high"})
	if strings.Count(text, "TestSaveWrites") < 1 || strings.Count(text, "TestLoadReads") < 1 {
		t.Errorf("two files must list both tests:\n%s", text)
	}

	// changed=WORKTREE reads the working tree's changed files.
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "store"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"store/store.go", "store/load.go"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("package store\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(root, "store/load.go"), []byte("package store\n\nfunc Load() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text, res = answer(t, sess, "tests", map[string]any{"changed": "WORKTREE", "min_confidence": "high"})
	if res.IsError {
		t.Fatalf("tests changed=WORKTREE failed:\n%s", text)
	}
	if !strings.Contains(text, "TestLoadReads") || strings.Contains(text, "TestSaveWrites") {
		t.Errorf("changed=WORKTREE must list only the changed file's test:\n%s", text)
	}

	text, res = answer(t, sess, "tests", map[string]any{"changed": "HEAD~9"})
	if !res.IsError {
		t.Errorf("an unknown changed value must be refused:\n%s", text)
	}
}
