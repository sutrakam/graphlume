package registry

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestInvariantsLifecycleAndStaleness(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	reg := New(db)
	root := t.TempDir()
	srcPath := filepath.Join(root, "pkg", "pay", "pack.go")
	if err := os.MkdirAll(filepath.Dir(srcPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcPath, []byte("package pay\n\nfunc PackMessage(pin string) string {\n\treturn \"masked\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	run, err := reg.BeginRun(ctx, "fast", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fid, err := w.AddFile(ctx, &model.File{Path: "pkg/pay/pack.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{
		FileID: fid, Name: "PackMessage", FQN: "pay.PackMessage", Kind: model.KindFunction,
		Signature: "func PackMessage(pin string) string", Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode, Range: model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	// Agent proposes pending invariant -> must NOT appear in approved MCP lookup.
	pending, err := reg.AddInvariant(ctx, Invariant{
		TargetKind: TargetSymbol,
		TargetKey:  "pkg/pay/pack.go::PackMessage",
		Title:      "Never log Field 52 PIN block",
		Body:       "Use RedactField52() before structured logging.",
		Severity:   SeverityBlock,
		Status:     StatusPending,
		ProposedBy: "agent:claude-code",
	})
	if err != nil {
		t.Fatalf("AddInvariant pending: %v", err)
	}
	got, err := reg.ApprovedInvariantsForTargets(ctx, "pkg/pay/pack.go", "pkg/pay/pack.go::PackMessage", ModulePrefixesForFile("pkg/pay/pack.go"), 5, 1536)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("pending invariant leaked into approved lookup: %+v", got)
	}

	// Compute AST hash & human-approve.
	astHash, err := reg.ComputeSymbolASTHash(ctx, root, "pkg/pay/pack.go::PackMessage")
	if err != nil || astHash == "" {
		t.Fatalf("ComputeSymbolASTHash = %q, %v", astHash, err)
	}
	if err := reg.ApproveInvariant(ctx, pending.ID, "human:satya", astHash); err != nil {
		t.Fatalf("ApproveInvariant: %v", err)
	}

	// Also add a module-level warn invariant and repo-level info invariant to verify severity ordering.
	if _, err := reg.AddInvariant(ctx, Invariant{
		TargetKind: TargetRepo,
		TargetKey:  "*",
		Title:      "Keep pure Go",
		Body:       "No CGO in default build.",
		Severity:   SeverityInfo,
		Status:     StatusApproved,
		ProposedBy: "human:satya",
		ApprovedBy: "human:satya",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddInvariant(ctx, Invariant{
		TargetKind: TargetModule,
		TargetKey:  "pkg/pay/*",
		Title:      "ISO-8583 framing",
		Body:       "Validate bitmap lengths.",
		Severity:   SeverityWarn,
		Status:     StatusApproved,
		ProposedBy: "human:satya",
		ApprovedBy: "human:satya",
	}); err != nil {
		t.Fatal(err)
	}

	got, err = reg.ApprovedInvariantsForTargets(ctx, "pkg/pay/pack.go", "pkg/pay/pack.go::PackMessage", ModulePrefixesForFile("pkg/pay/pack.go"), 5, 1536)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d approved invariants, want 3", len(got))
	}
	if got[0].Severity != SeverityBlock || got[1].Severity != SeverityWarn || got[2].Severity != SeverityInfo {
		t.Fatalf("wrong severity order: %v, %v, %v", got[0].Severity, got[1].Severity, got[2].Severity)
	}

	// Edit the symbol body on disk and verify ReconcileInvariantStaleness marks it stale.
	if err := os.WriteFile(srcPath, []byte("package pay\n\nfunc PackMessage(pin string) string {\n\treturn \"changed\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	staleN, err := reg.ReconcileInvariantStaleness(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if staleN != 1 {
		t.Fatalf("staleN = %d, want 1", staleN)
	}
	inv, err := reg.GetInvariant(ctx, pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Status != StatusStale {
		t.Fatalf("status after body edit = %q, want stale", inv.Status)
	}
}
