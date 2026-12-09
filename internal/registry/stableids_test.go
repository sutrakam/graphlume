package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestOverloadAddedKeepsOtherOverloadsEdges: an overload added beside an
// existing method sorts before it, so the existing method's ordinal, and with
// it its stable key, moves. Matching by key alone would hand the old row (and
// every edge into it) to the new overload. The existing method keeps its row,
// its id and the edge from the unchanged caller; the new one gets a new row.
func TestOverloadAddedKeepsOtherOverloadsEdges(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	m := func(id int64, line, params int) model.Symbol {
		return model.Symbol{ID: id, Kind: model.KindMethod, Name: "m", FQN: "A.m",
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 2}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode, ParamCount: model.Arity(params)}
	}
	a := []model.Symbol{m(-1, 3, 1)}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "A.java", Language: "java", ContentHash: "a1"}, a, nil); err != nil {
		t.Fatal(err)
	}
	oldID := a[0].ID
	oldKey := storedKeys(t, r, run.ID, "A.java")[oldID]
	b := []model.Symbol{{ID: -1, Kind: model.KindMethod, Name: "caller", FQN: "B.caller",
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 4}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	call := model.Edge{SrcID: -1, DstID: oldID, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
		Evidence: model.Evidence{FilePath: "B.java", Range: model.Range{Start: model.Position{Line: 2}},
			Source: model.SourceSourceCode, Detail: "t"}}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "B.java", Language: "java", ContentHash: "b1"}, b,
		[]model.Edge{call}); err != nil {
		t.Fatal(err)
	}
	callerID := b[0].ID

	// m() is added above m(int).
	edited := []model.Symbol{m(-1, 3, 0), m(-2, 7, 1)}
	if keys := StableKeys("A.java", edited); keys[0] != oldKey {
		t.Fatalf("the added overload's key %q is not the old method's %q; the fixture does not shift the ordinal", keys[0], oldKey)
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "A.java", Language: "java", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if rep.Fallback || rep.Kept != 1 || rep.Added != 1 || rep.Removed != 0 {
		t.Fatalf("report %+v, want one kept, one added, none removed, no fallback", rep)
	}
	if edited[1].ID != oldID {
		t.Errorf("m(int) has id %d, want its old %d", edited[1].ID, oldID)
	}
	if edited[0].ID == oldID || edited[0].ID <= 0 {
		t.Errorf("the added m() has id %d, want a new row", edited[0].ID)
	}
	if n := edgeCount(t, r, callerID, oldID); n != 1 {
		t.Errorf("caller -> m(int): %d edges, want the 1 kept", n)
	}
	if n := edgeCount(t, r, callerID, edited[0].ID); n != 0 {
		t.Errorf("caller -> m(): %d edges; the edge followed the key to the new overload", n)
	}
	if len(rep.Touching) != 0 {
		t.Errorf("touching %v, want none: no edge was lost", rep.Touching)
	}
}

// TestCrashDuringInPlaceUpdateLeavesOldState, registry half: a write that
// fails after the matched rows were updated and before the file's transaction
// commits leaves the file's rows, ids, keys and incoming edges as they were.
// The process-kill half is in internal/pipeline.
func TestInPlaceUpdateFailureLeavesOldState(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	before := storedKeys(t, r, runID, "a.go")
	edited := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 13, 15, 1),
		inplaceSym(-2, model.KindFunction, "Fresh", 25, 27, 0),
	}
	err := r.ApplyFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		func(*FileTx) error { return errStop }, AllowCommittedRun(), WithStableIdentity())
	if err == nil {
		t.Fatal("ApplyFile succeeded; the test needs it to fail inside the transaction")
	}
	after := storedKeys(t, r, runID, "a.go")
	if len(after) != len(before) {
		t.Fatalf("a.go holds %d symbols after the failed write, want the %d it held", len(after), len(before))
	}
	for id, k := range before {
		if after[id] != k {
			t.Errorf("symbol %d: key %q after the failed write, want %q", id, after[id], k)
		}
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Save"]); n != 1 {
		t.Errorf("Caller -> Save: %d edges, want 1", n)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Keep"]); n != 1 {
		t.Errorf("Caller -> Keep: %d edges, want 1", n)
	}
}

var errStop = stopError("stop inside the file's transaction")

type stopError string

func (e stopError) Error() string { return string(e) }
