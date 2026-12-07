package pipeline

import (
	"context"
	"testing"
)

// The streamed import records which indexes it imported, as the batch import
// does: without the record the next resolve finds no cache entry and imports
// every unchanged index again.
func TestStreamedImportRecordsItsImports(t *testing.T) {
	ctx := context.Background()
	imports := func(stream bool) int {
		t.Helper()
		root, reg, runID, _ := streamRepo(t)
		fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
		cfg := autoConfig()
		cfg.IndexerStreamingProof = stream
		out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: cfg, Runner: fake,
			BeforeImport: func(context.Context) (int64, func(), error) { return runID, func() {}, nil }})
		if out.Err != nil {
			t.Fatal(out.Err)
		}
		if out.Imported() != 2 {
			t.Fatalf("imported %d of 2", out.Imported())
		}
		rows, err := reg.CompilerImports(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	batch := imports(false)
	if batch == 0 {
		t.Fatal("the batch import recorded nothing; the fixture does not exercise the record")
	}
	if streamed := imports(true); streamed != batch {
		t.Errorf("streamed import recorded %d imports, batch %d", streamed, batch)
	}
}

// An import stopped part way (a crash, a failed lock) has written some edges
// and coverage and not the final proof, and has recorded no import. The next
// pass therefore imports again rather than skipping, and ends in the state a
// clean import makes.
func TestAnInterruptedStreamedImportIsRepairedByTheNextPass(t *testing.T) {
	ctx := context.Background()
	_, want, _ := streamedRun(t, false, nil)

	root, reg, runID, db := streamRepo(t)
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	cfg := autoConfig()
	cfg.IndexerStreamingProof = true
	locks := 0
	stopped := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: cfg, Runner: fake,
		BeforeImport: func(context.Context) (int64, func(), error) {
			locks++
			if locks > 1 {
				return 0, nil, context.Canceled
			}
			return runID, func() {}, nil
		}})
	if stopped.Err == nil {
		t.Fatal("the interrupted pass reported no error")
	}
	if rows, err := reg.CompilerImports(ctx, runID); err != nil || len(rows) != 0 {
		t.Fatalf("an interrupted pass recorded imports: %v, %v", rows, err)
	}

	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: cfg, Runner: fake,
		BeforeImport: func(context.Context) (int64, func(), error) { return runID, func() {}, nil }})
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	if out.Imported() != 2 {
		t.Fatalf("the next pass imported %d of 2", out.Imported())
	}
	if got := streamDump(t, db, runID); got != want {
		t.Fatalf("state after the repair differs from a clean import\nclean:\n%s\nrepaired:\n%s", want, got)
	}
}
