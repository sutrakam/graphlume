package registry

import (
	"context"
	"sort"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The summaries are fresh only for the published run with nothing pending.
func TestDependencySummariesAreFreshOnlyWithNothingPending(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	fresh := func(run int64) bool {
		t.Helper()
		s, err := d.r.DependencySummaries(ctx, run)
		if err != nil {
			t.Fatal(err)
		}
		f := s.Fresh()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return f
	}
	if !fresh(d.run) {
		t.Fatal("a published run with nothing pending is not fresh")
	}
	if _, err := d.r.AddResolvedEdges(ctx, d.run, []model.Edge{d.edge("A", "U", model.EdgeCalls, model.ConfidenceLow, "lone/a.go", 9)}); err != nil {
		t.Fatal(err)
	}
	if fresh(d.run) {
		t.Error("fresh with a touched file")
	}
	if _, err := d.r.UpdateFileRollup(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if !fresh(d.run) {
		t.Error("not fresh after the update")
	}
	if err := d.r.MarkFileRollupStale(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if fresh(d.run) {
		t.Error("fresh with the whole run marked for a sum")
	}
	if err := d.r.RefreshFileRollup(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if !fresh(d.run) {
		t.Error("not fresh after the full sum")
	}
	staging, err := d.r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if fresh(staging.ID) {
		t.Error("a run being written is fresh; nothing is summed until it is published")
	}
}

// Each read returns what the rules ask for, through one transaction.
func TestDependencySummaryReads(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	s, err := d.r.DependencySummaries(ctx, d.run)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	des, err := s.DirEdges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(des) != 5 {
		t.Errorf("DirEdges: %+v; want 5 pairs", des)
	}
	paths, err := s.FilePaths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if paths[d.file["e//u.go"]] != "e//u.go" {
		t.Errorf("FilePaths: %v", paths)
	}

	over, err := s.FanoutAbove(ctx, model.ConfidenceMedium, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(over) != 1 || over[0] != (SymbolFanout{SrcID: d.sym["C"], FileID: d.file["core/c.go"], SrcLine: 3, N: 2}) {
		t.Errorf("FanoutAbove(medium, 1) = %+v; want C with 2", over)
	}
	all, err := s.FanoutAbove(ctx, model.ConfidenceLow, 0)
	if err != nil {
		t.Fatal(err)
	}
	var top *SymbolFanout
	for i := range all {
		if all[i].SrcID == d.sym["top"] {
			top = &all[i]
		}
	}
	if len(all) != 5 || top == nil || !top.SrcTopLevel || top.FileID != d.file["main.go"] || top.N != 1 {
		t.Errorf("FanoutAbove(low, 0) = %+v; want 5 definitions, the top level of main.go among them", all)
	}

	pairSet := func(ps []FilePair) map[FilePair]bool {
		m := map[FilePair]bool{}
		for _, p := range ps {
			m[p] = true
		}
		return m
	}
	f := d.file
	medium, err := s.FilePairs(ctx, policy.DependencyKinds, model.ConfidenceMedium, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantMedium := map[FilePair]bool{
		{f["lone/a.go"], f["solo/b.go"]}: true, {f["solo/b.go"], f["lone/a.go"]}: true, {f["core/c_test.go"], f["lone/a.go"]}: true,
		{f["main.go"], f["core/c.go"]}: true, {f["core/c.go"], f["e//u.go"]}: true,
	}
	if got := pairSet(medium); len(got) != len(wantMedium) || len(medium) != len(wantMedium) {
		t.Errorf("FilePairs(medium) = %v; want %v", got, wantMedium)
	} else {
		for p := range wantMedium {
			if !got[p] {
				t.Errorf("FilePairs(medium) lacks %v", p)
			}
		}
	}
	high, err := s.FilePairs(ctx, policy.DependencyKinds, model.ConfidenceHigh, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(high) != 3 {
		t.Errorf("FilePairs(high) = %v; want a->b, c_test->a, main->c", high)
	}
	fromC, err := s.FilePairs(ctx, policy.DependencyKinds, model.ConfidenceLow, []int64{f["core/c.go"]}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromC) != 1 || fromC[0] != (FilePair{f["core/c.go"], f["e//u.go"]}) {
		t.Errorf("FilePairs(from core/c.go) = %v; want core/c.go -> e//u.go (READS is not a dependency)", fromC)
	}

	between, err := s.EdgesBetween(ctx, []int64{f["core/c.go"]}, []int64{f["e//u.go"]}, policy.DependencyKinds)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range between {
		if e.SrcID != d.sym["C"] || e.DstID != d.sym["U"] || e.DstFileID != f["e//u.go"] || e.SrcFileID != f["core/c.go"] {
			t.Errorf("EdgesBetween: unexpected %+v", e)
		}
		kinds = append(kinds, string(e.Kind))
	}
	sort.Strings(kinds)
	if len(kinds) != 2 || kinds[0] != "CALLS" || kinds[1] != "REFERENCES" {
		t.Errorf("EdgesBetween(core/c.go, e//u.go) kinds %v; want CALLS and REFERENCES", kinds)
	}

	written, err := s.EdgesWrittenIn(ctx, []string{"lone/a.go"}, []int64{f["main.go"]}, policy.DependencyKinds)
	if err != nil {
		t.Fatal(err)
	}
	var sawA, sawTop bool
	for _, e := range written {
		switch e.SrcID {
		case d.sym["A"]:
			sawA = e.EvidenceFile == "lone/a.go" && e.DstFileID == f["solo/b.go"]
		case d.sym["top"]:
			sawTop = e.SrcTopLevel && e.EvidenceFile == "" && e.SrcFileID == f["main.go"]
		default:
			t.Errorf("EdgesWrittenIn: unexpected %+v", e)
		}
	}
	if !sawA || !sawTop || len(written) != 2 {
		t.Errorf("EdgesWrittenIn = %+v; want A -> B (written in lone/a.go) and main.go's top-level import (no evidence)", written)
	}

	names, err := s.SymbolNames(ctx, []int64{d.sym["A"], d.sym["U"], d.sym["A"]})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[d.sym["A"]] != "A" || names[d.sym["U"]] != "U" {
		t.Errorf("SymbolNames = %v", names)
	}
}
