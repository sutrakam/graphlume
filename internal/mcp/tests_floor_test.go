package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedWeakTests gives `settle` one test that calls it through a low edge
// (TestGuess) and a struct in a test file that refers to it (TestHarness).
// With proven set, TestProven also calls it through a high edge.
func seedWeakTests(proven bool) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		src, _ := w.AddFile(ctx, &model.File{Path: "pay/settle.go", Language: "go", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 100})
		tst, _ := w.AddFile(ctx, &model.File{Path: "other/flow_test.go", Language: "go", ContentHash: "c2", ParseStatus: "ok", SizeBytes: 100})
		sym := func(file int64, kind model.EntityKind, name string, line int) int64 {
			id, _ := w.AddSymbol(ctx, &model.Symbol{
				FileID: file, Kind: kind, Name: name, FQN: "pay." + name, Exported: true,
				Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			})
			return id
		}
		target := sym(src, model.KindFunction, "settle", 1)
		guess := sym(tst, model.KindFunction, "TestGuess", 10)
		harness := sym(tst, model.KindClass, "TestHarness", 20)
		real := sym(tst, model.KindFunction, "TestProven", 30)
		_ = w.Flush(ctx)
		_ = w.Close()
		edge := func(from int64, line int, kind model.EdgeKind, conf model.Confidence) model.Edge {
			return model.Edge{SrcID: from, DstID: target, Kind: kind, Confidence: conf,
				Evidence: model.Evidence{FilePath: "other/flow_test.go", Range: model.Range{Start: model.Position{Line: line}},
					Source: model.SourceSourceCode, Detail: "seeded"}}
		}
		edges := []model.Edge{
			edge(guess, 11, model.EdgeCalls, model.ConfidenceLow),
			edge(harness, 21, model.EdgeReferences, model.ConfidenceHigh),
		}
		if proven {
			edges = append(edges, edge(real, 31, model.EdgeCalls, model.ConfidenceHigh))
		}
		if _, err := reg.AddResolvedEdges(ctx, runID, edges); err != nil {
			panic(err)
		}
	}
}

// The tests tool has a floor under "proven": a test linked to the symbol only
// by a low-confidence call is listed as a guess and counted as one, and a
// struct in a Go test file is not a test to run.
func TestTestsToolDoesNotCountALowLinkAsProof(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedWeakTests(false))
	res := callTool(t, fs.sess, "tests", map[string]any{"symbol": "settle"})
	resp := structured(t, res.StructuredContent)
	text := resultText(res)
	if !strings.Contains(resp.Summary, "1 test(s), 0 proven by a call edge") {
		t.Errorf("summary = %q, want one test and none proven", resp.Summary)
	}
	if !strings.Contains(resp.Summary, "1 of them rest only on low-confidence evidence") {
		t.Errorf("summary = %q, want the weak-only count", resp.Summary)
	}
	if !strings.Contains(text, "not known to be tested") {
		t.Errorf("an answer with only guesses must say so:\n%s", text)
	}
	for _, it := range resp.Items {
		if it.Name == "TestHarness" {
			t.Errorf("a struct in a test file is listed as a test: %+v", it)
		}
		if it.Name == "TestGuess" && it.Confidence != "low" {
			t.Errorf("TestGuess keeps its confidence marker: %+v", it)
		}
	}

	fs = newFullServer(t, seedWeakTests(true))
	resp = structured(t, callTool(t, fs.sess, "tests", map[string]any{"symbol": "settle"}).StructuredContent)
	if !strings.Contains(resp.Summary, "2 test(s), 1 proven by a call edge") ||
		!strings.Contains(resp.Summary, "1 of them rest only on low-confidence evidence") {
		t.Errorf("summary = %q, want two tests, one proven, one weak", resp.Summary)
	}
	for _, n := range resp.Notes {
		if strings.Contains(n, "not known to be tested") {
			t.Errorf("a proven test exists; the all-guesses note must not appear: %q", n)
		}
	}
}
