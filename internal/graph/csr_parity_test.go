package graph

import (
	"context"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// assertSameResult fails unless the CSR answer matches the SQL answer in
// nodes (id, depth, via, confidence), truncation and pruned hubs.
func assertSameResult(t *testing.T, got, want Result) {
	t.Helper()
	if !reflect.DeepEqual(ids(got.Nodes), ids(want.Nodes)) {
		t.Fatalf("node ids = %v, want %v", ids(got.Nodes), ids(want.Nodes))
	}
	for _, w := range want.Nodes {
		g := nodeByID(t, got, w.SymbolID)
		if g.Depth != w.Depth || g.Confidence != w.Confidence || g.Via != w.Via {
			t.Errorf("node %d = depth %d conf %v via %v, want depth %d conf %v via %v",
				w.SymbolID, g.Depth, g.Confidence, g.Via, w.Depth, w.Confidence, w.Via)
		}
	}
	if got.Truncated != want.Truncated || got.TruncatedReason != want.TruncatedReason {
		t.Errorf("truncated = %v %q, want %v %q", got.Truncated, got.TruncatedReason, want.Truncated, want.TruncatedReason)
	}
	if !reflect.DeepEqual(got.PrunedHubs, want.PrunedHubs) {
		t.Errorf("PrunedHubs = %+v, want %+v", got.PrunedHubs, want.PrunedHubs)
	}
}

// TestCSRTraverseKeepsRootsWithoutEdges: LoadCSR indexes only symbols that
// appear in an edge, and the CSR walk used to drop any root it did not know.
// The SQL walk returns every root at depth 0, so an isolated symbol, an
// unknown id, or a root in a run with no edges came back empty under serve.
func TestCSRTraverseKeepsRootsWithoutEdges(t *testing.T) {
	cases := []struct {
		name     string
		edges    []tedge
		isolated []int64
		q        Query
	}{
		{"isolated root", []tedge{e(1, 2)}, []int64{9}, Query{Roots: []int64{9}, Direction: Outgoing}},
		{"unknown root", []tedge{e(1, 2)}, nil, Query{Roots: []int64{99}, Direction: Both}},
		{"mixed roots", []tedge{e(1, 2), e(2, 3)}, []int64{9}, Query{Roots: []int64{99, 1, 9}, Direction: Outgoing}},
		{"no edges in the run", nil, []int64{5}, Query{Roots: []int64{5}, Direction: Incoming}},
		{"isolated root with hub pruning", []tedge{e(1, 2)}, []int64{9}, Query{Roots: []int64{9, 1}, Direction: Outgoing, HubDegreeLimit: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sqlGraph := build(t, c.edges, c.isolated...)
			csrGraph := New(sqlGraph.db, WithCSR())
			want, err := sqlGraph.Traverse(context.Background(), c.q)
			if err != nil {
				t.Fatalf("sql traverse: %v", err)
			}
			got, err := csrGraph.Traverse(context.Background(), c.q)
			if err != nil {
				t.Fatalf("csr traverse: %v", err)
			}
			assertSameResult(t, got, want)
		})
	}
}

// newPercentileFixture builds a run whose degree distribution differs by
// filter: eleven CALLS sources of out-degree 100 (node 2 among them, reached
// from root 1), and thirty sources with one low-confidence REFERENCES edge
// each. Most symbols are leaves with no out-edges at all.
func newPercentileFixture(t *testing.T) *Graph {
	t.Helper()
	edges := []tedge{e(1, 2)}
	next := int64(10_000)
	fan := func(src int64, n int) {
		for i := 0; i < n; i++ {
			edges = append(edges, e(src, next))
			next++
		}
	}
	fan(2, 100)
	for src := int64(10); src < 20; src++ {
		fan(src, 100)
	}
	for src := int64(30); src < 60; src++ {
		edges = append(edges, e(src, next).withKind(model.EdgeReferences).withConf(model.ConfidenceLow))
		next++
	}
	return build(t, edges)
}

// TestCSRHubPercentileMatchesSQL: the CSR percentile counted leaves (zero
// degree), ignored the query's kind and confidence filters, cached one
// distribution per direction across differently filtered queries, and left a
// negative HubDegreeLimit in force instead of falling back to the percentile.
// Each made serve prune different hubs than the SQL walk.
func TestCSRHubPercentileMatchesSQL(t *testing.T) {
	sqlGraph := newPercentileFixture(t)
	csrGraph := New(sqlGraph.db, WithCSR())
	base := Query{Roots: []int64{1}, Direction: Outgoing, MaxDepth: 3, MaxNodes: 10_000}
	with := func(f func(*Query)) Query { q := base; f(&q); return q }

	// Ordered: the unfiltered walk runs first so a distribution cached for it
	// would leak into the filtered walks after it.
	queries := []struct {
		name string
		q    Query
	}{
		{"unfiltered", with(func(q *Query) { q.HubPercentile = 0.5 })},
		{"calls only", with(func(q *Query) { q.HubPercentile = 0.5; q.Kinds = []model.EdgeKind{model.EdgeCalls} })},
		{"high confidence", with(func(q *Query) { q.HubPercentile = 0.5; q.MinConfidence = model.ConfidenceHigh })},
		{"both directions", with(func(q *Query) { q.HubPercentile = 0.9; q.Direction = Both })},
		{"negative limit falls back to the percentile", with(func(q *Query) { q.HubPercentile = 0.5; q.HubDegreeLimit = -1 })},
		{"negative limit alone prunes nothing", with(func(q *Query) { q.HubDegreeLimit = -5 })},
		{"explicit limit wins", with(func(q *Query) { q.HubPercentile = 0.5; q.HubDegreeLimit = 99 })},
	}
	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			want, err := sqlGraph.Traverse(context.Background(), tc.q)
			if err != nil {
				t.Fatalf("sql traverse: %v", err)
			}
			got, err := csrGraph.Traverse(context.Background(), tc.q)
			if err != nil {
				t.Fatalf("csr traverse: %v", err)
			}
			assertSameResult(t, got, want)
		})
	}
}

// TestHubPercentileRejectsNonFinite: NaN compares false against every bound,
// so it passed the (0, 1] check, turned pruning off without a word, and as a
// cache key never matched itself. Both walks refuse it, and every other value
// outside (0, 1].
func TestHubPercentileRejectsNonFinite(t *testing.T) {
	sqlGraph := newPercentileFixture(t)
	csrGraph := New(sqlGraph.db, WithCSR())
	for _, pct := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.5, 1.5} {
		q := Query{Roots: []int64{1}, Direction: Outgoing, HubPercentile: pct}
		for name, g := range map[string]*Graph{"sql": sqlGraph, "csr": csrGraph} {
			_, err := g.Traverse(context.Background(), q)
			if err == nil {
				t.Errorf("%s: HubPercentile %v accepted", name, pct)
				continue
			}
			if !strings.Contains(err.Error(), "percentile") {
				t.Errorf("%s: error %q does not name the percentile", name, err)
			}
		}
	}
}

// TestCSRTraverseValidatesLikeSQL: called directly, the CSR walk returned the
// roots for an invalid direction (SQL errors) and errored on empty roots (SQL
// returns an empty result).
func TestCSRTraverseValidatesLikeSQL(t *testing.T) {
	csr, err := NewCSRGraph(1, []EdgeRecord{{SrcID: 1, DstID: 2, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh}})
	if err != nil {
		t.Fatal(err)
	}
	sqlGraph := build(t, []tedge{e(1, 2)})

	bad := Query{Roots: []int64{1}, Direction: Direction(7)}
	if _, err := csr.Traverse(context.Background(), bad); err == nil {
		t.Error("csr: invalid direction accepted")
	}
	if _, err := sqlGraph.Traverse(context.Background(), bad); err == nil {
		t.Error("sql: invalid direction accepted")
	}

	got, err := csr.Traverse(context.Background(), Query{Direction: Outgoing})
	if err != nil {
		t.Fatalf("csr: empty roots: %v", err)
	}
	if len(got.Nodes) != 0 || got.Truncated {
		t.Errorf("csr: empty roots = %+v, want an empty result", got)
	}

	// An unknown root on a snapshot built from records comes back at depth 0.
	got, err = csr.Traverse(context.Background(), Query{Roots: []int64{42}, Direction: Outgoing})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids(got.Nodes), []int64{42}) {
		t.Errorf("unknown root = %v, want [42]", ids(got.Nodes))
	}
}
