package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedChargeWithCalls defines Charge and records one call of it per outcome,
// each on a receiver; resolved ones are bound to Charge.
func seedChargeWithCalls(outcomes ...registry.Resolution) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		f := model.File{Path: "billing/billing.go", Language: "go", ContentHash: "e1", ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &f)
		sym := model.Symbol{
			FileID: fid, Kind: model.KindFunction, Name: "Charge", FQN: "billing.Charge", Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		sid, _ := w.AddSymbol(ctx, &sym)
		for i := range outcomes {
			_ = w.AddReference(ctx, fid, registry.Reference{
				Name: "Charge", Kind: "reference.call", Receiver: "svc", Line: 10 + i,
			})
		}
		_ = w.Flush(ctx)
		_ = w.Close()
		var rs []registry.RefOutcome
		for i, o := range outcomes {
			r := registry.RefOutcome{RefID: int64(i + 1), Resolution: o}
			if o == registry.ResolutionResolved {
				r.SymbolID = sid
			}
			rs = append(rs, r)
		}
		if len(rs) > 0 {
			if err := reg.MarkResolutions(ctx, rs); err != nil {
				panic(err)
			}
		}
	}
}

func TestImpactLowerBoundWhenReceiversUnresolved(t *testing.T) {
	sess := newGraphTestServer(t, seedChargeWithCalls(registry.ResolutionResolved, registry.ResolutionUnresolved, registry.ResolutionAmbiguous))
	_, res := answer(t, sess, "impact", map[string]any{"symbol": "Charge"})
	if res.IsError {
		t.Fatal("impact failed")
	}
	r := structured(t, res.StructuredContent)
	if r.Epistemic != "lower-bound" {
		t.Fatalf("epistemic = %q, want lower-bound", r.Epistemic)
	}
	joined := strings.Join(r.Causes, "\n")
	if !strings.Contains(joined, "1 call(s) of Charge are on a receiver the index could not bind") ||
		!strings.Contains(joined, "1 call(s) of Charge match more than one overload") {
		t.Fatalf("causes do not name both gaps:\n%s", joined)
	}
}

func TestImpactExactWhenFullyResolved(t *testing.T) {
	sess := newGraphTestServer(t, seedChargeWithCalls(registry.ResolutionResolved, registry.ResolutionResolved))
	_, res := answer(t, sess, "impact", map[string]any{"symbol": "Charge"})
	r := structured(t, res.StructuredContent)
	if r.Epistemic != "exact" || len(r.Causes) != 0 {
		t.Fatalf("epistemic = %q causes = %v, want exact and none", r.Epistemic, r.Causes)
	}
}
