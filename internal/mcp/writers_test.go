package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedWriters(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/state.go", Language: "go", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 900}
	fid, _ := w.AddFile(ctx, &f)
	sym := func(kind model.EntityKind, name string, line int) int64 {
		s := model.Symbol{FileID: fid, Kind: kind, Name: name, FQN: "svc." + name,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	field := sym(model.KindField, "balance", 3)
	setter := sym(model.KindFunction, "Deposit", 10)
	reader := sym(model.KindFunction, "Show", 20)
	_ = w.Flush(ctx)
	_ = w.Close()
	edge := func(src int64, kind model.EdgeKind, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: field, Kind: kind, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: f.Path, Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "assignment target"}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		edge(setter, model.EdgeWrites, 12), edge(reader, model.EdgeReferences, 22)})
}

// TestWritersListsOnlyTheWriteSites: the writers action answers "who writes
// this field" from WRITES edges and does not list plain references.
func TestWritersListsOnlyTheWriteSites(t *testing.T) {
	fs := newFullServer(t, seedWriters, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "writers", "name": "balance"}))
	if !strings.Contains(text, "Deposit") {
		t.Errorf("the writer is missing:\n%s", text)
	}
	if strings.Contains(text, "Show") {
		t.Errorf("a reader is listed as a writer:\n%s", text)
	}
	if strings.Contains(text, "Unknown action") {
		t.Fatalf("writers is not routed:\n%s", text)
	}
}
