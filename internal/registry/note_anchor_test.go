package registry

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// indexOneSymbol commits a run holding a single function symbol of path.
func indexOneSymbol(t *testing.T, reg *Registry, path, name string, start, end int, sig string) {
	t.Helper()
	ctx := context.Background()
	run, err := reg.BeginRun(ctx, "fast", "c")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h-" + name, ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{
		FileID: fid, Name: name, FQN: "pay." + name, Kind: model.KindFunction, Signature: sig,
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		Range: model.Range{Start: model.Position{Line: start}, End: model.Position{Line: end}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
}

func anchoredNote(t *testing.T) (*Registry, string, string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := New(db)
	root := t.TempDir()
	src := "package pay\n\nfunc Pack(pin string) string {\n\tif pin == \"\" {\n\t\treturn \"\"\n\t}\n\treturn \"masked\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, "pay.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	indexOneSymbol(t, reg, "pay.go", "Pack", 3, 8, "func Pack(pin string) string")
	inv, err := reg.AddInvariant(ctx, Invariant{
		TargetKind: TargetSymbol, TargetKey: "pay.go::Pack", Title: "Never log the PIN",
		Body: "Redact before logging.", Severity: SeverityWarn, Status: StatusPending, ProposedBy: "human:t",
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := reg.ComputeSymbolASTHash(ctx, root, inv.TargetKey)
	if err != nil || h == "" {
		t.Fatalf("hash %q %v", h, err)
	}
	if err := reg.ApproveInvariant(ctx, inv.ID, "human:t", h); err != nil {
		t.Fatal(err)
	}
	if err := reg.AnchorInvariant(ctx, root, inv.ID); err != nil {
		t.Fatalf("AnchorInvariant: %v", err)
	}
	return reg, root, inv.ID
}

func TestNoteSurvivesRename(t *testing.T) {
	ctx := context.Background()
	reg, root, id := anchoredNote(t)
	renamed := "package pay\n\nfunc PackPIN(pin string) string {\n\tif pin == \"\" {\n\t\treturn \"\"\n\t}\n\treturn \"masked\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, "pay.go"), []byte(renamed), 0o600); err != nil {
		t.Fatal(err)
	}
	indexOneSymbol(t, reg, "pay.go", "PackPIN", 3, 8, "func PackPIN(pin string) string")

	if _, err := reg.ReconcileInvariantStaleness(ctx, root); err != nil {
		t.Fatal(err)
	}
	inv, err := reg.GetInvariant(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Status != StatusApproved || inv.AnchorGrade != GradeMoved || inv.TargetKey != "pay.go::PackPIN" {
		t.Fatalf("after rename: status=%q grade=%q key=%q", inv.Status, inv.AnchorGrade, inv.TargetKey)
	}
	// A second pass at the new place is exact.
	if _, err := reg.ReconcileInvariantStaleness(ctx, root); err != nil {
		t.Fatal(err)
	}
	if inv, _ = reg.GetInvariant(ctx, id); inv.AnchorGrade != GradeExact {
		t.Fatalf("second pass grade = %q, want exact", inv.AnchorGrade)
	}
}

func TestNoteMarkedStale(t *testing.T) {
	ctx := context.Background()
	reg, root, id := anchoredNote(t)
	changed := "package pay\n\nfunc PackPIN(pin string) string {\n\treturn pin + \"x\"\n}\n"
	if err := os.WriteFile(filepath.Join(root, "pay.go"), []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	indexOneSymbol(t, reg, "pay.go", "PackPIN", 3, 5, "func PackPIN(pin string) string")

	n, err := reg.ReconcileInvariantStaleness(ctx, root)
	if err != nil || n != 1 {
		t.Fatalf("stale count = %d, %v", n, err)
	}
	all, err := reg.ListInvariants(ctx, "all", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != id || all[0].Status != StatusStale || all[0].AnchorGrade != GradeStale {
		t.Fatalf("stale note must stay listed as stale: %+v", all)
	}
	if all[0].AnchorQuote == "" {
		t.Fatal("the stale note lost its quote")
	}
}
