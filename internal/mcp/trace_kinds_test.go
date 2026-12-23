package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedRefAndCall has serve reach render twice over: a reference the compiler
// proved and a call graded medium, as trpc's serveOgImage and renderOgImage.
func seedRefAndCall(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "og/serve.ts", Language: "typescript", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 400}
	fid, _ := w.AddFile(ctx, &f)
	sym := func(name string, line int) int64 {
		s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: "og." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 5}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	serve, render := sym("serve", 1), sym("render", 20)
	_ = w.Flush(ctx)
	_ = w.Close()
	edge := func(kind model.EdgeKind, conf model.Confidence, src model.SourceType) model.Edge {
		return model.Edge{SrcID: serve, DstID: render, Kind: kind, Confidence: conf,
			Evidence: model.Evidence{FilePath: f.Path, Range: model.Range{Start: model.Position{Line: 3}}, Source: src}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		edge(model.EdgeReferences, model.ConfidenceExact, model.SourceCompiler),
		edge(model.EdgeCalls, model.ConfidenceMedium, model.SourceSourceCode),
	})
}

// A route whose hop is a reference says that it is not a call chain and how
// to ask for one (E2E D13).
func TestTraceSaysWhenAHopIsNotACall(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedRefAndCall)
	text := resultText(callTool(t, fs.sess, "trace", map[string]any{"from": "serve", "to": "render"}))
	if strings.Contains(text, "references serve -> render") && !strings.Contains(text, `pass kinds=["CALLS"]`) {
		t.Fatalf("a reference hop is not called out:\n%s", text)
	}
	// The reference is proven, the route is not a proven call chain: the
	// verdict does not call it proven or safe to act on.
	if strings.Contains(text, "references serve -> render") {
		if strings.Contains(text, "verdict: proven") || strings.Contains(text, "Safe to act on") {
			t.Fatalf("a route through a reference is graded proven:\n%s", text)
		}
		if !strings.Contains(text, "verdict: strong") || !strings.Contains(text, "not every hop is a call (1 references)") ||
			!strings.Contains(text, `next_step: Every hop is true at its tier, but a hop that is not a call`) {
			t.Fatalf("the verdict does not say the route is proven hops but not calls:\n%s", text)
		}
	}
	text = resultText(callTool(t, fs.sess, "trace", map[string]any{"from": "serve", "to": "render", "kinds": []string{"CALLS"}}))
	if !strings.Contains(text, "calls serve -> render") || strings.Contains(text, "Not every hop shown is a call") {
		t.Fatalf("kinds=CALLS:\n%s", text)
	}
}
