package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedLoweredProof is a Go call the type check proved, then lowered because
// the callee's file changed after it (registry.LowerEdited).
func seedLoweredProof(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	add := func(path, name string) int64 {
		f := model.File{Path: path, Language: "go", ContentHash: "h" + name, ParseStatus: "ok"}
		fileID, _ := w.AddFile(ctx, &f)
		s := model.Symbol{FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "p." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	caller, callee := add("q/q.go", "Caller"), add("p/p.go", "Callee")
	_ = w.Flush(ctx)
	_ = w.Close()
	if _, err := reg.UpgradeEdges(ctx, runID, []model.Edge{{SrcID: caller, DstID: callee, Kind: model.EdgeCalls,
		Confidence: model.ConfidenceExact,
		Evidence: model.Evidence{FilePath: "q/q.go", Range: model.Range{Start: model.Position{Line: 4}},
			Source: model.SourceCompiler, Detail: registry.GoTypesDetail}}}); err != nil {
		panic(err)
	}
	if n, err := reg.LowerEdited(ctx, runID, []string{"p/p.go"}, ""); err != nil || n != 1 {
		panic(err)
	}
}

// TestLoweredProofIsNeverSilent: callers, callees and symbol each say that a
// compiler edge is high because its proof predates an edit, and why.
func TestLoweredProofIsNeverSilent(t *testing.T) {
	sess := newFullServer(t, seedLoweredProof).sess
	const reason = "compiler proof predates the edit to p/p.go; run graphlume resolve to re-prove"
	for _, c := range []struct {
		tool, name string
	}{{"callers", "Callee"}, {"callees", "Caller"}, {"symbol", "Callee"}, {"symbol", "Caller"}} {
		text := resultText(callTool(t, sess, c.tool, map[string]any{"name": c.name}))
		if !strings.Contains(text, reason) {
			t.Errorf("%s %s does not give the reason %q:\n%s", c.tool, c.name, reason, text)
		}
		if c.tool != "symbol" && !strings.Contains(text, "confidence=high source=compiler") {
			t.Errorf("%s %s does not show the lowered edge as high from the compiler:\n%s", c.tool, c.name, text)
		}
	}
}
