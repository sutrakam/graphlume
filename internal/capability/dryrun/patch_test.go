package dryrun

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestAnalyzePatchDetectsBrokenCallers(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}

	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}

	// File 1: target definition file (service.go)
	f1ID, err := w.AddFile(ctx, &model.File{
		Path:        "pkg/service.go",
		Language:    "go",
		ContentHash: "h1",
	})
	if err != nil {
		t.Fatal(err)
	}

	symTargetID, err := w.AddSymbol(ctx, &model.Symbol{
		FileID:     f1ID,
		Name:       "ProcessItem",
		FQN:        "pkg.ProcessItem",
		Kind:       model.KindFunction,
		Signature:  "func ProcessItem(id string) error",
		Confidence: model.ConfidenceHigh,
		Source:     model.SourceSourceCode,
		Range: model.Range{
			Start: model.Position{Line: 5},
			End:   model.Position{Line: 10},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// File 2: caller file (handler.go)
	f2ID, err := w.AddFile(ctx, &model.File{
		Path:        "pkg/handler.go",
		Language:    "go",
		ContentHash: "h2",
	})
	if err != nil {
		t.Fatal(err)
	}

	symCallerID, err := w.AddSymbol(ctx, &model.Symbol{
		FileID:     f2ID,
		Name:       "HandleRequest",
		FQN:        "pkg.HandleRequest",
		Kind:       model.KindFunction,
		Signature:  "func HandleRequest()",
		Confidence: model.ConfidenceHigh,
		Source:     model.SourceSourceCode,
		Range: model.Range{
			Start: model.Position{Line: 12},
			End:   model.Position{Line: 20},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Edge: HandleRequest -> ProcessItem
	_, err = w.AddEdge(ctx, &model.Edge{
		SrcID:      symCallerID,
		DstID:      symTargetID,
		Kind:       model.EdgeCalls,
		Confidence: model.ConfidenceHigh,
		Evidence:   model.Evidence{FilePath: "pkg/handler.go", Source: model.SourceSourceCode},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	g := graph.New(db)

	// Scenario 1: Propose changing signature of ProcessItem from `func(id string)` to `func(id string, ctx context.Context)`
	newContent := `package pkg

import "context"

func ProcessItem(id string, ctx context.Context) error {
	return nil
}
`
	rep, err := AnalyzePatch(ctx, reg, g, run.ID, "pkg/service.go", newContent)
	if err != nil {
		t.Fatalf("AnalyzePatch: %v", err)
	}

	if rep.Safe {
		t.Fatalf("expected patch to be unsafe, got safe=true")
	}
	if rep.BrokenCount != 1 {
		t.Fatalf("expected 1 broken caller, got %d", rep.BrokenCount)
	}
	if rep.BrokenCallers[0].CallerName != "HandleRequest" {
		t.Fatalf("expected caller HandleRequest, got %s", rep.BrokenCallers[0].CallerName)
	}

	// Scenario 2: Propose safe content (keeping same signature)
	safeContent := `package pkg

func ProcessItem(id string) error {
	// modified body only
	return nil
}
`
	repSafe, err := AnalyzePatch(ctx, reg, g, run.ID, "pkg/service.go", safeContent)
	if err != nil {
		t.Fatalf("AnalyzePatch safe: %v", err)
	}
	if !repSafe.Safe {
		t.Fatalf("expected patch to be safe, got unsafe: %+v", repSafe)
	}
	if repSafe.BrokenCount != 0 {
		t.Fatalf("expected 0 broken callers, got %d", repSafe.BrokenCount)
	}
}

// A dry run compares a definition's old line, read from the index, with its
// new one. The index holds masked text (security.RedactFile), so the new
// content must be read the same way. If it is not, a changed value reads as a
// changed signature, and the proposed value is printed in the report.
func TestAnalyzePatchComparesTerraformAsIndexed(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	const path = "infra/main.tf"
	fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "hcl", ContentHash: "h1", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	indexed, _ := security.RedactFile(path, "locals {\n  token = \"old-value-1\"\n}\n")
	if err := w.IndexFileText(ctx, fid, path, indexed); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{
		FileID: fid, Name: "local.token", FQN: path + ":local.token", Kind: model.KindConstant,
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		Range: model.Range{Start: model.Position{Line: 2}, End: model.Position{Line: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	rep, err := AnalyzePatch(ctx, reg, graph.New(db), run.ID, path, "locals {\n  token = \"new-value-2\"\n}\n")
	if err != nil {
		t.Fatalf("AnalyzePatch: %v", err)
	}
	blob, _ := json.Marshal(rep)
	if strings.Contains(string(blob), "new-value-2") {
		t.Errorf("the proposed value was printed: %s", blob)
	}
	for _, d := range rep.SymbolDiffs {
		if d.Name == "local.token" && d.Change == ChangeSymbolModified {
			t.Errorf("a changed value read as a changed signature: %+v", d)
		}
	}
}

// Methods of one name on different types are different definitions: an edit
// that changes none of them reports no broken caller (E2E D1).
func TestAnalyzePatchKeepsSameNamedMethodsApart(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	const path = "app/shapes.go"
	content := "package app\n\n// Helper does nothing useful.\nfunc Helper(s string) string { return s }\n\ntype Shape interface{ Area() float64 }\ntype Sq struct{ S float64 }\ntype Circ struct{ R float64 }\n\nfunc (s Sq) Area() float64   { return s.S * s.S }\nfunc (c Circ) Area() float64 { return 3.14 * c.R * c.R }\nfunc Total(xs []Shape) float64 { return xs[0].Area() }\nfunc DirectSq() float64 { return Sq{2}.Area() }\n"
	fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h1", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(name, fqn string, kind model.EntityKind, sig string, line int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Name: name, FQN: path + ":" + fqn, Kind: kind, Signature: sig,
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			Range: model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line}}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("Helper", "Helper", model.KindFunction, "func Helper(s string) string", 4)
	shapeArea := add("Area", "Shape.Area", model.KindMethod, "type Shape interface{ Area() float64 }", 6)
	sqArea := add("Area", "Sq.Area", model.KindMethod, "func (s Sq) Area() float64", 10)
	add("Area", "Circ.Area", model.KindMethod, "func (c Circ) Area() float64", 11)
	total := add("Total", "Total", model.KindFunction, "func Total(xs []Shape) float64", 12)
	direct := add("DirectSq", "DirectSq", model.KindFunction, "func DirectSq() float64", 13)
	for _, e := range [][2]int64{{total, shapeArea}, {direct, sqArea}} {
		if _, err := w.AddEdge(ctx, &model.Edge{SrcID: e[0], DstID: e[1], Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: path, Source: model.SourceCompiler}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	for name, edited := range map[string]string{
		"comment only":    strings.Replace(content, "does nothing useful", "does nothing", 1),
		"body of Sq.Area": strings.Replace(content, "s.S * s.S }", "s.S * s.S * 1 }", 1),
		"unchanged":       content,
	} {
		rep, err := AnalyzePatch(ctx, reg, graph.New(db), run.ID, path, edited)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !rep.Safe || len(rep.BrokenCallers) != 0 {
			t.Errorf("%s: want no broken caller, got %+v\n%s", name, rep.BrokenCallers, rep.Summary)
		}
	}
	// A real signature change of one Area still names that method's caller only.
	rep, err := AnalyzePatch(ctx, reg, graph.New(db), run.ID, path, strings.Replace(content, "func (s Sq) Area() float64", "func (s Sq) Area(k int) float64", 1))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.BrokenCallers) != 1 || rep.BrokenCallers[0].CallerName != "DirectSq" {
		t.Errorf("Sq.Area signature change: want DirectSq only, got %+v", rep.BrokenCallers)
	}
}
