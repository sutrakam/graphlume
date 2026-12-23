package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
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
	parallelTest(t)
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
	parallelTest(t)
	sess := newGraphTestServer(t, seedChargeWithCalls(registry.ResolutionResolved, registry.ResolutionResolved))
	_, res := answer(t, sess, "impact", map[string]any{"symbol": "Charge"})
	r := structured(t, res.StructuredContent)
	if r.Epistemic != "exact" || len(r.Causes) != 0 {
		t.Fatalf("epistemic = %q causes = %v, want exact and none", r.Epistemic, r.Causes)
	}
}

// TestImpactOnAValueClaimsNoCompleteness: "exact" says every CALL of the name
// was attributed. A module-level constant is read, not called, and reads are
// not recorded as references, so a constant that a hundred files import has
// no calls to miss and would be called "exact" with every one of its users
// out of sight (, the import fan-out case).
func TestImpactOnAValueClaimsNoCompleteness(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		f := model.File{Path: "src/config.ts", Language: "typescript", ContentHash: "c1", ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &f)
		sym := model.Symbol{
			FileID: fid, Kind: model.KindConstant, Name: "config", FQN: "src/config.ts:config", Exported: true,
			Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 1}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		_, _ = w.AddSymbol(ctx, &sym)
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	_, res := answer(t, sess, "impact", map[string]any{"symbol": "config"})
	if res.IsError {
		t.Fatal("impact failed")
	}
	if r := structured(t, res.StructuredContent); r.Epistemic == "exact" {
		t.Fatalf("impact on a constant claims epistemic exact; its reads are not recorded, so completeness is unknown")
	}
}

// TestImpactOnAnOverloadChosenByGuessIsAmbiguous: two overloads of print take
// one argument each, and a call whose argument type the resolver cannot read
// is bound to the first declaration by choice (low). Asked about either
// overload, impact must say AMBIGUOUS and must not claim it saw every call:
// the call may be the other overload's (, the Java and C#
// same-arity overload case).
func TestImpactOnAnOverloadChosenByGuessIsAmbiguous(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		f := model.File{Path: "app/Printer.java", Language: "java", ContentHash: "p1", ParseStatus: "ok"}
		fid, _ := w.AddFile(ctx, &f)
		var ids []int64
		for _, line := range []int{4, 6, 9} {
			name, fqn := "print", "app/Printer.java:Printer.print"
			if line == 9 {
				name, fqn = "run", "app/Printer.java:Printer.run"
			}
			sym := model.Symbol{
				FileID: fid, Kind: model.KindMethod, Name: name, FQN: fqn, Exported: true,
				Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 1}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			}
			id, _ := w.AddSymbol(ctx, &sym)
			ids = append(ids, id)
		}
		_ = w.AddReference(ctx, fid, registry.Reference{Name: "print", Kind: "reference.call", Receiver: "this", Line: 10})
		_ = w.Flush(ctx)
		_ = w.Close()
		if err := reg.MarkResolutions(ctx, []registry.RefOutcome{{RefID: 1, Resolution: registry.ResolutionResolved, SymbolID: ids[0]}}); err != nil {
			panic(err)
		}
		if _, err := reg.AddResolvedEdges(ctx, runID, []model.Edge{{
			SrcID: ids[2], DstID: ids[0], Kind: model.EdgeCalls, Confidence: model.ConfidenceLow,
			Evidence: model.Evidence{
				FilePath: "app/Printer.java", Range: model.Range{Start: model.Position{Line: 10}},
				Source: model.SourceSourceCode,
				Detail: "declared on the enclosing type, overloaded: 2 declarations of print on Printer; the first (app/Printer.java:Printer.print) was taken",
			},
		}}); err != nil {
			panic(err)
		}
	})
	for _, line := range []int{4, 6} {
		_, res := answer(t, sess, "impact", map[string]any{"symbol": "print", "path": "app/Printer.java", "line": line, "min_confidence": "low"})
		if res.IsError {
			t.Fatalf("impact on the overload at line %d failed", line)
		}
		r := structured(t, res.StructuredContent)
		if !strings.HasPrefix(r.Summary, "AMBIGUOUS") {
			t.Errorf("overload at line %d: the first line does not say AMBIGUOUS: %q", line, r.Summary)
		}
		if r.Epistemic == "exact" {
			t.Errorf("overload at line %d: epistemic exact, though a call was bound to one overload by choice", line)
		}
	}
}
