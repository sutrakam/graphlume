package cli

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/diffguard"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestGuardCallerCountReadsARealIndex runs the blast-radius caller count
// against an indexed store, so a column the edge view does not have fails
// here instead of reading as zero callers.
func TestGuardCallerCountReadsARealIndex(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	ctx := context.Background()
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	run, err := registry.New(db).CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var saveID int64
	if err := db.QueryRowContext(ctx,
		`SELECT id FROM symbols WHERE index_run_id = ? AND name = 'Save'`, run.ID).Scan(&saveID); err != nil {
		t.Fatal(err)
	}
	n, err := symbolCallerCount(ctx, db, run.ID, saveID)
	if err != nil {
		t.Fatalf("caller count: %v", err)
	}
	if n != 2 {
		t.Fatalf("Save has %d distinct callers, want 2 (Settle and Refund)", n)
	}

	found := checkIndexBlastRadius(ctx, dbPath, map[string]bool{"svc/repo.go": true}, 2)
	if len(found) != 1 || found[0].RuleID != diffguard.RuleUncoveredBlastRadius || found[0].BeforeCnt != 2 {
		t.Fatalf("blast radius over svc/repo.go = %+v, want one %s finding with 2 callers", found, diffguard.RuleUncoveredBlastRadius)
	}
}
