package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedDiamond builds a -> {x, y, z} -> d. Hops through x and z are high, and
// the way out of y is medium. When stubX is set, x is an
// external stub (no source of its own).
func seedDiamond(stubX bool) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		fid, _ := w.AddFile(ctx, &model.File{Path: "svc/d.go", Language: "go", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 100})
		sym := func(name string, line int, src model.SourceType) int64 {
			id, _ := w.AddSymbol(ctx, &model.Symbol{
				FileID: fid, Kind: model.KindFunction, Name: name, FQN: "svc." + name, Exported: true,
				Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
				Confidence: model.ConfidenceHigh, Source: src,
			})
			return id
		}
		a := sym("a", 1, model.SourceSourceCode)
		xsrc := model.SourceSourceCode
		if stubX {
			xsrc = model.SourceExternal
		}
		x := sym("x", 10, xsrc)
		y := sym("y", 20, model.SourceSourceCode)
		z := sym("z", 30, model.SourceSourceCode)
		d := sym("d", 40, model.SourceSourceCode)
		_ = w.Flush(ctx)
		_ = w.Close()
		edge := func(src, dst int64, line int, c model.Confidence) model.Edge {
			return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: c,
				Evidence: model.Evidence{FilePath: "svc/d.go", Range: model.Range{Start: model.Position{Line: line}},
					Source: model.SourceSourceCode, Detail: "same package"}}
		}
		_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
			edge(a, x, 2, model.ConfidenceHigh), edge(x, d, 11, model.ConfidenceHigh),
			edge(a, y, 3, model.ConfidenceHigh), edge(y, d, 21, model.ConfidenceMedium),
			edge(a, z, 4, model.ConfidenceHigh), edge(z, d, 31, model.ConfidenceHigh),
		})
	}
}

func TestTraceWeakestHopConfidence(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	resp := structured(t, callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "leaf"}).StructuredContent)
	if resp.Route == nil || resp.Route.Confidence != "medium" {
		t.Fatalf("one route whose weakest hop is medium, got %+v", resp.Route)
	}
	if resp.Route.Routes != 1 || resp.Route.Capped {
		t.Errorf("single uncapped route expected: %+v", resp.Route)
	}
	// Across tied routes the strongest of them speaks: x is high throughout.
	fs = newFullServer(t, seedDiamond(false))
	resp = structured(t, callTool(t, fs.sess, "trace", map[string]any{"from": "a", "to": "d"}).StructuredContent)
	if resp.Route == nil || resp.Route.Confidence != "high" {
		t.Errorf("best tied route is high, got %+v", resp.Route)
	}
}

func TestTraceReportsTiedRoutes(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedDiamond(false))
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "a", "to": "d"})
	resp := structured(t, res.StructuredContent)
	if resp.Route == nil || resp.Route.Routes != 3 || resp.Route.Shown != 3 || resp.Route.Capped {
		t.Fatalf("three tied routes, all shown, not capped: %+v", resp.Route)
	}
	if !strings.Contains(resultText(res), "3 tied") {
		t.Errorf("the rendered answer omits the route count:\n%s", resultText(res))
	}
}

func TestTraceAvoidsStubHubs(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedDiamond(true))
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "a", "to": "d"})
	resp := structured(t, res.StructuredContent)
	if resp.Route == nil || resp.Route.Routes != 3 {
		t.Fatalf("all three routes still counted: %+v", resp.Route)
	}
	// x has the lowest id and would list first; being a stub it lists last.
	at := map[string]int{}
	for i, it := range resp.Items {
		for _, n := range []string{"a -> x", "a -> y", "a -> z"} {
			if strings.Contains(it.Name, n) {
				at[n] = i
			}
		}
	}
	if len(at) != 3 || at["a -> x"] < at["a -> y"] || at["a -> x"] < at["a -> z"] {
		t.Errorf("the route through the stub must rank last: %v", at)
	}
	if !strings.Contains(resultText(res), "no source of its own") {
		t.Errorf("stub hop is not labelled:\n%s", resultText(res))
	}
}
