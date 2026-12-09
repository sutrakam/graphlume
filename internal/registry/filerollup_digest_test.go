package registry

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// reresolveC deletes core/c.go's outgoing edges and writes back the ones
// given, as re-resolving the file does.
func (d *depRun) reresolveC(edges ...model.Edge) {
	d.t.Helper()
	ctx := context.Background()
	if _, err := d.db.ExecContext(ctx, `DELETE FROM edges_v WHERE index_run_id = ? AND src_id = ?`, d.run, d.sym["C"]); err != nil {
		d.t.Fatal(err)
	}
	if _, err := d.r.AddResolvedEdges(ctx, d.run, edges); err != nil {
		d.t.Fatal(err)
	}
}

// A file re-resolved to exactly the rows it had (a touch, or an edit that
// moves no definition and no call) is recorded as touched by the triggers,
// but its rollup rows are not written again: its row digest is unchanged.
// A real change is still written, and the result matches a full sum.
func TestUnchangedDigestSkipsWrite(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	before := d.rollupRows()
	cEdges := []model.Edge{
		d.edge("C", "U", model.EdgeReferences, model.ConfidenceLow, "core/c.go", 4),
		d.edge("C", "U", model.EdgeCalls, model.ConfidenceMedium, "core/c.go", 5),
		d.edge("C", "C2", model.EdgeCalls, model.ConfidenceHigh, "core/c.go", 6),
		d.edge("C", "B", model.EdgeReads, model.ConfidenceHigh, "core/c.go", 7),
	}

	d.reresolveC(cEdges...)
	var touched int
	if err := d.db.QueryRowContext(ctx, `SELECT count(*) FROM file_rollup_dirty WHERE index_run_id = ?`, d.run).Scan(&touched); err != nil {
		t.Fatal(err)
	}
	if touched == 0 {
		t.Fatal("the triggers recorded no touched file; the test does not exercise the scoped update")
	}
	up, err := d.r.UpdateFileRollupReport(ctx, d.run)
	if err != nil {
		t.Fatal(err)
	}
	if up.Full {
		t.Fatal("a one-file re-resolution rewrote the whole rollup; this test is about the scoped update")
	}
	if up.FilesWritten != 0 {
		t.Fatalf("FilesWritten = %d after rows identical to the old ones; want 0", up.FilesWritten)
	}
	if up.FilesSkipped != touched {
		t.Fatalf("FilesSkipped = %d; want the %d touched files", up.FilesSkipped, touched)
	}
	if got := d.rollupRows(); !reflect.DeepEqual(got, before) {
		t.Fatalf("rollup changed by an unchanged re-resolution:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(before, "\n"))
	}
	d.assertMatchesTheEdges("after an unchanged re-resolution")

	// A real change: C's read of B becomes a call. core/c.go and solo/b.go
	// are written; e//u.go, whose rows are the same, is not.
	cEdges[3] = d.edge("C", "B", model.EdgeCalls, model.ConfidenceHigh, "core/c.go", 7)
	d.reresolveC(cEdges...)
	up, err = d.r.UpdateFileRollupReport(ctx, d.run)
	if err != nil {
		t.Fatal(err)
	}
	if up.Full || up.FilesWritten != 2 {
		t.Fatalf("update = %+v; want the scoped update to write core/c.go and solo/b.go", up)
	}
	scoped := d.rollupRows()
	if err := d.r.RefreshFileRollup(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if full := d.rollupRows(); !reflect.DeepEqual(scoped, full) {
		t.Fatalf("scoped rollup:\n%s\nfull sum:\n%s", strings.Join(scoped, "\n"), strings.Join(full, "\n"))
	}
	d.assertMatchesTheEdges("after a changed re-resolution")

	// The full sum recorded the digests the scoped update compares with: the
	// same rows again write nothing.
	d.reresolveC(cEdges...)
	if up, err = d.r.UpdateFileRollupReport(ctx, d.run); err != nil || up.FilesWritten != 0 {
		t.Fatalf("update after a full sum = %+v, %v; want nothing written", up, err)
	}
}
