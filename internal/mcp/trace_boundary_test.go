package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedDispatchBoundary builds entry -> middle, where middle calls
// `h.Run()` on a receiver whose type the source does not state. The call is
// ambiguous: two Run methods exist, and a third, unrelated Run lives in a
// type the receiver text does not name. target is called by Alpha.Run only.
func seedDispatchBoundary(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	fl, _ := w.AddFile(ctx, &model.File{Path: "svc/flow.go", Language: "go", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 100})
	fa, _ := w.AddFile(ctx, &model.File{Path: "svc/alpha.go", Language: "go", ContentHash: "c2", ParseStatus: "ok", SizeBytes: 100})
	fb, _ := w.AddFile(ctx, &model.File{Path: "svc/beta.go", Language: "go", ContentHash: "c3", ParseStatus: "ok", SizeBytes: 100})
	sym := func(fileID int64, kind model.EntityKind, name, fqn string, line, end int) int64 {
		id, _ := w.AddSymbol(ctx, &model.Symbol{
			FileID: fileID, Kind: kind, Name: name, FQN: fqn, Exported: true,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		return id
	}
	entry := sym(fl, model.KindFunction, "entry", "svc.entry", 1, 10)
	middle := sym(fl, model.KindFunction, "middle", "svc.middle", 20, 30)
	alpha := sym(fa, model.KindMethod, "Run", "svc.Alpha.Run", 1, 8)
	sym(fb, model.KindMethod, "Run", "svc.Beta.Run", 1, 8)
	target := sym(fa, model.KindFunction, "target", "svc.target", 20, 25)
	_ = w.AddReference(ctx, fl, registry.Reference{Name: "Run", Kind: "reference.call", Receiver: "alpha", Line: 25, Col: 3})
	_ = w.Flush(ctx)
	_ = w.Close()
	_ = alpha

	edge := func(src, dst int64, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "svc/flow.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "same package"}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{edge(entry, middle, 5), edge(alpha, target, 5)})
	// The call at flow.go:25 stays pending: ambiguous or not yet bound, it has no edge.
}

func TestTraceBoundaryReport(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedDispatchBoundary)
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "target"})
	if res.IsError {
		t.Fatalf("trace failed:\n%s", resultText(res))
	}
	resp := structured(t, res.StructuredContent)
	if resp.Boundary == nil || len(resp.Boundary.Sites) != 1 {
		t.Fatalf("want one dispatch site, got %+v\n%s", resp.Boundary, resultText(res))
	}
	site := resp.Boundary.Sites[0]
	if site.In != "svc.middle" || site.Path != "svc/flow.go" || site.Line != 25 || site.Call != "Run" {
		t.Errorf("wrong dispatch site: %+v", site)
	}
	// The visible key is the receiver text "alpha": it shortlists Alpha.Run.
	if !site.Keyed || len(site.Candidates) != 1 || !strings.Contains(site.Candidates[0], "svc.Alpha.Run") {
		t.Errorf("candidates not shortlisted by the receiver: %+v", site)
	}
	if site.CandidateCount != 2 || resp.Boundary.NotFollowed != 2 {
		t.Errorf("both Run definitions are paths not followed: %+v", resp.Boundary)
	}
	// No guessed edge: still no route, and no hop item was invented.
	if len(resp.Items) != 0 || !strings.Contains(resp.Summary, "No route found") {
		t.Errorf("a guessed edge appeared: %q %v", resp.Summary, resp.Items)
	}
	if text := resultText(res); !strings.Contains(text, "svc/flow.go:25") {
		t.Errorf("rendered answer omits the dispatch site:\n%s", text)
	}
}

// A route that exists carries no boundary report, and neither does a clean
// no-route answer with no unbound call on the reachable side.
func TestTraceBoundaryAbsentWhenNothingUnbound(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "leaf", "to": "entry"})
	if resp := structured(t, res.StructuredContent); resp.Boundary != nil {
		t.Errorf("unexpected boundary: %+v", resp.Boundary)
	}
}
