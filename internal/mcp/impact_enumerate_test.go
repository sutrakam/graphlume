package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedChargeSites is Charge with one caller at each of exact, medium and low.
func seedChargeSites(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "billing/billing.go", Language: "go", ContentHash: "b1", ParseStatus: "ok"}
	fileID, _ := w.AddFile(ctx, &f)
	sym := func(name string, line int) int64 {
		s := model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "billing." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 2}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	charge := sym("Charge", 3)
	callers := map[int64]model.Confidence{
		sym("Checkout", 10): model.ConfidenceExact,
		sym("Retry", 20):    model.ConfidenceMedium,
		sym("Audit", 30):    model.ConfidenceLow,
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	var edges []model.Edge
	for id, c := range callers {
		src := model.SourceSourceCode
		if c == model.ConfidenceExact {
			src = model.SourceCompiler
		}
		edges = append(edges, model.Edge{
			SrcID: id, DstID: charge, Kind: model.EdgeCalls, Confidence: c,
			Evidence: model.Evidence{FilePath: f.Path, Range: model.Range{Start: model.Position{Line: int(id) + 40}},
				Source: src},
		})
	}
	if _, err := reg.AddResolvedEdges(ctx, runID, edges); err != nil {
		panic(err)
	}
}

// impact with enumerate lists every direct site in its bucket, the low one
// included, with the count of each, and refuses a confidence floor.
func TestImpactToolEnumeratesSitesByBucket(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedChargeSites)
	text, res := answer(t, sess, "impact", map[string]any{"symbol": "Charge", "enumerate": true})
	if res.IsError {
		t.Fatalf("impact enumerate failed:\n%s", text)
	}
	for _, want := range []string{
		"3 direct site(s): 1 compiler_proven, 1 review_required, 1 low_confidence",
		"compiler_proven: a CALLS edge to the target",
		"low_confidence: a CALLS edge to the target",
		"not a safe automated rewrite",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("answer does not say %q:\n%s", want, text)
		}
	}
	if i, j := strings.Index(text, "Checkout"), strings.Index(text, "Audit"); i < 0 || j < 0 || i > j {
		t.Errorf("the compiler_proven site is not listed before the low one:\n%s", text)
	}

	text, res = answer(t, sess, "impact", map[string]any{"symbol": "Charge", "enumerate": true, "min_confidence": "high"})
	if !res.IsError || !strings.Contains(text, "enumerate") {
		t.Errorf("enumerate with a floor was accepted:\n%s", text)
	}
}

// impact in dry_run mode checks a planned edit: the callers to update, and
// each planned target the index lacks named as not in the index.
func TestImpactToolDryRunPlansAnEdit(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedChargeSites)
	text, res := answer(t, sess, "impact", map[string]any{
		"mode":            "dry_run",
		"planned_symbols": []string{"Charge", "ChargeV2"},
		"planned_files":   []string{"billing/billing.go", "billing/ledger.go"},
	})
	if res.IsError {
		t.Fatalf("dry run failed:\n%s", text)
	}
	for _, want := range []string{
		"Dry run of 1 planned symbol(s) in 1 planned file(s): 1 proven or high caller(s) to update",
		"2 planned target(s) not in index (new, excluded, or misspelled)",
		"ChargeV2", "symbol: not in index (new, excluded, or misspelled)",
		"billing/ledger.go", "file: not in index (new, excluded, or misspelled)",
		"Checkout calls planned Charge (CALLS)",
		"Charge has 2 more direct site(s) at medium or low",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("dry run does not say %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Retry calls planned") {
		t.Errorf("a medium site is listed among the callers to update:\n%s", text)
	}

	for _, args := range []map[string]any{
		{"mode": "bogus", "symbol": "Charge"},
		{"symbol": "Charge", "planned_symbols": []string{"Charge"}},
		{"mode": "dry_run"},
		{"mode": "dry_run", "planned_symbols": []string{"Charge"}, "min_confidence": "high"},
		{},
	} {
		if text, res := answer(t, sess, "impact", args); !res.IsError {
			t.Errorf("impact %v was accepted:\n%s", args, text)
		}
	}
}
