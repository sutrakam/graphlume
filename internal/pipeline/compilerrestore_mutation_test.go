package pipeline

import (
	"context"
	"testing"
)

// TestRestoreCompilerProofMovesTheMutationSequence: the repair writes the
// committed run's edges in place, so it moves the run's mutation sequence
// itself rather than relying on its caller to. A reader keeping a CSR snapshot
// or memoised hub limits reloads on that sequence.
func TestRestoreCompilerProofMovesTheMutationSequence(t *testing.T) {
	h, _ := restoreRepo(t)
	ctx := context.Background()
	h.write("src/other.rs", "// edited\npub fn target() {\n}\n")
	changes := h.replaceWithoutRestore()

	seq := func() int64 {
		var s int64
		if err := h.db.QueryRowContext(ctx, `SELECT mutation_seq FROM index_runs WHERE id = ?`, h.runID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := seq()
	r := RestoreCompilerProof(ctx, h.reg, h.runID, h.root, changes)
	if r.Err != nil || r.Restored != 1 {
		t.Fatalf("restore = %+v, want the one edge put back", r)
	}
	if after := seq(); after <= before {
		t.Errorf("mutation_seq = %d after restoring an edge, was %d", after, before)
	}
}
