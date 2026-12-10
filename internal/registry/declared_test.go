package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/declared"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func declaredFixture(t *testing.T) (*Registry, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, []fileSpec{
		{path: "a.go", lang: "go", hash: "h1", syms: []symSpec{
			{fqn: "a.go:Dispatch", name: "Dispatch", line: 1, kind: model.KindFunction},
		}},
		{path: "b.go", lang: "go", hash: "h2", syms: []symSpec{
			{fqn: "b.go:Handler", name: "Handler", line: 1, kind: model.KindFunction},
		}},
	}, []edgeSpec{
		{srcFQN: "a.go:Dispatch", dstFQN: "b.go:Handler", kind: model.EdgeReferences, conf: model.ConfidenceMedium, source: model.SourceSourceCode, evFile: "a.go", evLine: 3},
	})
	return r, run.ID, ids
}

func TestDeclaredEdgeAnswered(t *testing.T) {
	ctx := context.Background()
	r, run, ids := declaredFixture(t)
	st, err := r.BindDeclaredEdges(ctx, run, declared.File{Links: []declared.Link{
		{From: "a.go:Dispatch", To: "Handler", Kind: "CALLS", Reason: "plugin table"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if st.Linked != 1 || len(st.Stale) != 0 {
		t.Fatalf("stats %+v", st)
	}
	edges, err := r.EdgesFrom(ctx, run, []int64{ids["a.go:Dispatch"]}, model.EdgeCalls)
	if err != nil || len(edges) != 1 {
		t.Fatalf("edges %v %v", edges, err)
	}
	e := edges[0]
	if e.Evidence.Source != model.SourceDeclared || e.Confidence != model.ConfidenceHigh ||
		!strings.Contains(e.Evidence.Detail, "declared") || !strings.Contains(e.Evidence.Detail, "plugin table") {
		t.Fatalf("edge %+v", e)
	}
	// Running the pass again does not stack a second copy.
	if _, err := r.BindDeclaredEdges(ctx, run, declared.File{Links: []declared.Link{
		{From: "a.go:Dispatch", To: "Handler", Kind: "CALLS", Reason: "plugin table"},
	}}); err != nil {
		t.Fatal(err)
	}
	if edges, _ = r.EdgesFrom(ctx, run, []int64{ids["a.go:Dispatch"]}, model.EdgeCalls); len(edges) != 1 {
		t.Fatalf("after rerun %d edges", len(edges))
	}
}

func TestDeclaredEdgeStaleWhenEndpointGone(t *testing.T) {
	ctx := context.Background()
	r, run, ids := declaredFixture(t)
	st, err := r.BindDeclaredEdges(ctx, run, declared.File{Links: []declared.Link{
		{From: "a.go:Dispatch", To: "b.go:Removed", Kind: "CALLS", Reason: "gone"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if st.Linked != 0 || len(st.Stale) != 1 || !strings.Contains(st.Stale[0].Why, "b.go:Removed") {
		t.Fatalf("stats %+v", st)
	}
	if edges, _ := r.EdgesFrom(ctx, run, []int64{ids["a.go:Dispatch"]}, model.EdgeCalls); len(edges) != 0 {
		t.Fatalf("stale link wrote %v", edges)
	}
}

func TestDisputedEdgeHidden(t *testing.T) {
	ctx := context.Background()
	r, run, ids := declaredFixture(t)
	st, err := r.BindDeclaredEdges(ctx, run, declared.File{Disputed: []declared.Dispute{
		{From: "a.go:Dispatch", To: "b.go:Handler", Reason: "dead branch"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Disputed) != 1 || st.Disputed[0].Hidden != 1 || st.Disputed[0].Reason != "dead branch" {
		t.Fatalf("stats %+v", st)
	}
	if edges, _ := r.EdgesFrom(ctx, run, []int64{ids["a.go:Dispatch"]}, model.EdgeReferences); len(edges) != 0 {
		t.Fatalf("disputed edge still answered: %v", edges)
	}
	if !strings.Contains(st.DisputedNote(), "disputed") || !strings.Contains(st.DisputedNote(), "dead branch") {
		t.Fatalf("note %q", st.DisputedNote())
	}
}

func TestDeclaredEdgeConflictLabelled(t *testing.T) {
	ctx := context.Background()
	r, run, _ := declaredFixture(t)
	st, err := r.BindDeclaredEdges(ctx, run, declared.File{Links: []declared.Link{
		{From: "a.go:Dispatch", To: "b.go:Handler", Kind: "CALLS", Reason: "plugin table"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Conflicts) != 1 || !strings.Contains(st.Conflicts[0], "declared CALLS") ||
		!strings.Contains(st.Conflicts[0], "REFERENCES") {
		t.Fatalf("conflicts %v", st.Conflicts)
	}
}

func TestDeclaredNotesReadOnly(t *testing.T) {
	ctx := context.Background()
	r, run, ids := declaredFixture(t)
	f := declared.File{
		Links: []declared.Link{
			{From: "a.go:Dispatch", To: "b.go:Handler", Kind: "CALLS", Reason: "plugin table"},
			{From: "a.go:Dispatch", To: "b.go:Removed", Kind: "CALLS", Reason: "gone"},
		},
		Disputed: []declared.Dispute{{From: "a.go:Dispatch", To: "b.go:Handler", Reason: "dead branch"}},
	}
	notes, err := r.DeclaredNotes(ctx, run, f)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(notes, "\n")
	for _, want := range []string{"disputed, hidden from answers", "dead branch", "stale declared link", "b.go:Removed", "conflict", "REFERENCES"} {
		if !strings.Contains(all, want) {
			t.Errorf("notes lack %q: %s", want, all)
		}
	}
	if edges, _ := r.EdgesFrom(ctx, run, []int64{ids["a.go:Dispatch"]}, model.EdgeReferences); len(edges) != 1 {
		t.Fatalf("DeclaredNotes wrote: %d edges", len(edges))
	}
}

// TestDisputeLiftedRestoresEdges: taking a dispute out of links.yml brings the
// hidden edges back on the next pass, claim for claim, without a re-resolve,
// and a hidden edge does not count toward the resolver's precision.
func TestDisputeLiftedRestoresEdges(t *testing.T) {
	ctx := context.Background()
	r, run, ids := declaredFixture(t)
	if _, err := r.BindDeclaredEdges(ctx, run, declared.File{Disputed: []declared.Dispute{
		{From: "a.go:Dispatch", To: "b.go:Handler", Reason: "dead branch"},
	}}); err != nil {
		t.Fatal(err)
	}
	// A second pass with the dispute still in place keeps it hidden.
	if _, err := r.BindDeclaredEdges(ctx, run, declared.File{Disputed: []declared.Dispute{
		{From: "a.go:Dispatch", To: "b.go:Handler", Reason: "dead branch"},
	}}); err != nil {
		t.Fatal(err)
	}
	if edges, _ := r.EdgesFrom(ctx, run, []int64{ids["a.go:Dispatch"]}, model.EdgeReferences); len(edges) != 0 {
		t.Fatalf("disputed edge answered on the second pass: %v", edges)
	}
	if _, err := r.BindDeclaredEdges(ctx, run, declared.File{}); err != nil {
		t.Fatal(err)
	}
	r.MarkMutated(ctx, run) // as the pipeline does when its passes are done
	edges, err := r.EdgesFrom(ctx, run, []int64{ids["a.go:Dispatch"]}, model.EdgeReferences)
	if err != nil || len(edges) != 1 {
		t.Fatalf("edge not restored after the dispute was lifted: %v %v", edges, err)
	}
	e := edges[0]
	if e.Confidence != model.ConfidenceMedium || e.Evidence.Source != model.SourceSourceCode ||
		e.Evidence.FilePath != "a.go" || e.Evidence.Range.Start.Line != 3 {
		t.Fatalf("restored edge differs from the original: %+v", e)
	}
	var left int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edge_withdrawals`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("withdrawals left behind: %d %v", left, err)
	}
}
