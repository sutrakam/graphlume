package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedRuledOutReferences(t *testing.T) (*Registry, int64, []int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "diagnose")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	fid, err := w.AddFile(ctx, &model.File{
		Path: "a.go", Language: "go", ContentHash: "h-a", ParseStatus: "ok",
	})
	if err != nil {
		t.Fatalf("add file: %v", err)
	}
	symID, err := w.AddSymbol(ctx, &model.Symbol{
		FileID: fid, Kind: model.KindFunction, Name: "Valid", FQN: "a.Valid",
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 2}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
	})
	if err != nil {
		t.Fatalf("add symbol: %v", err)
	}
	for i, line := range []int{10, 20} {
		if err := w.AddReference(ctx, fid, Reference{
			Name: "Valid", Kind: "reference.call", Receiver: "json",
			Line: line, Col: i + 1,
		}); err != nil {
			t.Fatalf("add reference %d: %v", i, err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT id FROM symbol_references WHERE index_run_id = ? ORDER BY id`, run.ID)
	if err != nil {
		t.Fatalf("read reference ids: %v", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			t.Fatalf("scan id: %v", err)
		}
		ids = append(ids, id)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("read reference ids: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("staged %d references, want 2", len(ids))
	}

	if err := r.MarkResolutions(ctx, []RefOutcome{
		{RefID: ids[0], Resolution: ResolutionResolved, SymbolID: symID},
		{RefID: ids[1], Resolution: ResolutionAmbiguous},
	}); err != nil {
		t.Fatalf("mark resolutions: %v", err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatalf("commit run: %v", err)
	}
	return r, run.ID, ids
}

// TestClearCompilerProofPutsBackWhatItTookAway: MarkRuledOut unbound a
// reference the resolver had bound. Clearing the proof makes it pending
// again, so the next resolve decides it afresh instead of leaving it
// unresolved because of an index that is gone.
func TestClearCompilerProofPutsBackWhatItTookAway(t *testing.T) {
	ctx := context.Background()
	r, runID, refIDs := seedRuledOutReferences(t)

	if _, _, err := r.MarkRuledOut(ctx, refIDs); err != nil {
		t.Fatal(err)
	}
	if err := r.ClearCompilerProof(ctx, runID); err != nil {
		t.Fatal(err)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT resolution, prior_resolution, resolution_source FROM symbol_references WHERE id IN (?, ?)`, refIDs[0], refIDs[1])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]int{}
	for rows.Next() {
		var res, prior, src string
		if err := rows.Scan(&res, &prior, &src); err != nil {
			t.Fatal(err)
		}
		if prior != "" || src != "" {
			t.Errorf("prior_resolution %q resolution_source %q left behind", prior, src)
		}
		got[res]++
	}
	// refIDs[0] was resolved (now pending, to be re-bound); refIDs[1] was
	// ambiguous (back to ambiguous).
	if got["pending"] != 1 || got["ambiguous"] != 1 {
		t.Fatalf("resolutions after clearing = %v, want one pending and one ambiguous", got)
	}
}
