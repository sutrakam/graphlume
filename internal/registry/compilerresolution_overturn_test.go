package registry

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// addHeuristicEdgeAt writes the edge the resolver writes from a reference it
// bound: evidenced at the reference's own position.
func (f *crFixture) addHeuristicEdgeAt(t *testing.T, kind model.EdgeKind, line, col int, dst string) {
	t.Helper()
	if _, err := f.reg.UpgradeEdges(context.Background(), f.runID, []model.Edge{{
		SrcID: f.symIDs["caller"], DstID: f.symIDs[dst],
		Kind: kind, Confidence: model.ConfidenceMedium,
		Evidence: model.Evidence{
			FilePath: "use.go",
			Range:    model.Range{Start: model.Position{Line: line, Col: col}},
			Source:   model.SourceSourceCode, Detail: "multiple matches among imports",
		},
	}}); err != nil {
		t.Fatal(err)
	}
}

func (f *crFixture) edgesTo(t *testing.T, dst string) int {
	t.Helper()
	var n int
	if err := f.reg.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM edges WHERE index_run_id = ? AND dst_id = ?`, f.runID, f.symIDs[dst]).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// gitleaks: `tool.Driver.Rules = make([]Rules, 0)` at report/sarif.go:50 was
// bound by the resolver to config.Config.Rules, which wrote a medium WRITES
// edge there; go/types bound the same reference to report's own Rules. The
// settlement moved the reference and left the edge, so a full build kept one
// edge more than an incremental build of the same tree, where the settled
// reference is never bound heuristically again. Moving the reference now
// takes its edge with it, and records the withdrawal.
func TestCompilerMovingAReferenceRemovesTheEdgeTheResolverWroteFromIt(t *testing.T) {
	f := newCRFixture(t)
	f.bindRef(t, "Save", 100, 4, "OtherSave")
	f.addHeuristicEdgeAt(t, model.EdgeWrites, 100, 4, "OtherSave")
	f.addCompilerEdgeAt(t, 100, 9, "Save")

	st, err := f.reg.MarkCompilerResolutions(context.Background(), f.runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Corrected != 1 || st.Overturned != 1 {
		t.Fatalf("stats %+v, want one reference corrected and its edge overturned", st)
	}
	if n := f.edgesTo(t, "OtherSave"); n != 0 {
		t.Errorf("%d edge(s) to OtherSave left after the compiler moved the reference to Save", n)
	}
	if n := f.edgesTo(t, "Save"); n != 1 {
		t.Errorf("%d edge(s) to Save, want the compiler's one", n)
	}
	var withdrawn int
	if err := f.reg.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM edge_withdrawals WHERE index_run_id = ? AND dst_id = ? AND reason = ?`,
		f.runID, f.symIDs["OtherSave"], withdrawnCompilerContradicted).Scan(&withdrawn); err != nil {
		t.Fatal(err)
	}
	if withdrawn != 1 {
		t.Errorf("%d withdrawal(s) recorded, want the resolver's claim kept for the accuracy report", withdrawn)
	}
}

// An edge at another column of the line belongs to another reference, and a
// confirmed reference keeps its edge.
func TestCompilerSettlementKeepsEdgesOfOtherReferences(t *testing.T) {
	f := newCRFixture(t)
	f.bindRef(t, "Save", 100, 4, "OtherSave")
	f.addHeuristicEdgeAt(t, model.EdgeCalls, 100, 30, "OtherSave")
	f.addCompilerEdgeAt(t, 100, 9, "Save")

	st, err := f.reg.MarkCompilerResolutions(context.Background(), f.runID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Overturned != 0 || f.edgesTo(t, "OtherSave") != 1 {
		t.Errorf("stats %+v, edges to OtherSave %d: an edge at another column was removed", st, f.edgesTo(t, "OtherSave"))
	}
}
