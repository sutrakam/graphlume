package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedGoRename indexes a Go package pkg with an unexported helper, a sibling
// named Taken, and a caller in another package.
func seedGoRename(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	defer w.Close()
	add := func(path string, name string, exported bool, line int) (int64, int64) {
		f := model.File{Path: path, Language: "go", ContentHash: "h" + path + name, ParseStatus: "ok"}
		fID, _ := w.AddFile(ctx, &f)
		s := model.Symbol{FileID: fID, Kind: model.KindFunction, Name: name, FQN: path + "." + name, Exported: exported,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 2}},
			Confidence: model.ConfidenceExact, Source: model.SourceCompiler}
		id, err := w.AddSymbol(ctx, &s)
		if err != nil {
			panic(err)
		}
		return fID, id
	}
	_, helper := add("pkg/a.go", "helper", false, 1)
	_, _ = add("pkg/b.go", "Taken", true, 1)
	_, _ = add("other/c.go", "Elsewhere", true, 1)
	_, caller := add("other/d.go", "useIt", false, 1)
	_ = w.Flush(ctx)
	_ = w.Close()
	_, err = reg.AddResolvedEdges(ctx, runID, []model.Edge{{
		SrcID: caller, DstID: helper, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
		Evidence: model.Evidence{FilePath: "other/d.go", Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceCompiler},
	}})
	if err != nil {
		panic(err)
	}
}

func TestRenameCollisionWarns(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServerAt(t, t.TempDir(), seedGoRename)
	got := resultText(callTool(t, sess, "rename", map[string]any{"name": "helper", "new_name": "Taken"}))
	if !strings.Contains(got, "already defines Taken") || !strings.Contains(got, "pkg/b.go") {
		t.Errorf("a colliding new_name must warn with the existing definition:\n%s", got)
	}
	got = resultText(callTool(t, sess, "rename", map[string]any{"name": "helper", "new_name": "Elsewhere"}))
	if strings.Contains(got, "already defines") {
		t.Errorf("a same-named definition in another package is not a collision:\n%s", got)
	}
}

func TestRenameGoExportFlipFlagged(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServerAt(t, t.TempDir(), seedGoRename)
	got := resultText(callTool(t, sess, "rename", map[string]any{"name": "helper", "new_name": "Helper"}))
	if !strings.Contains(got, "changes whether helper is exported") || !strings.Contains(got, "other/d.go") {
		t.Errorf("an export flip must name the importers it breaks:\n%s", got)
	}
	got = resultText(callTool(t, sess, "rename", map[string]any{"name": "helper", "new_name": "fetch"}))
	if strings.Contains(got, "exported") {
		t.Errorf("a rename that keeps visibility must not flag a flip:\n%s", got)
	}
}
