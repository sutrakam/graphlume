package graph

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"unsafe"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestCSRPercentileResolvesOncePerFilterSet pins the CSR hub percentile to
// percentileQuery's definition (nodes with no edge in the direction do not
// count; rank MAX(1, total*pct)) and that each (percentile, direction, kinds,
// confidence) set is resolved once per snapshot.
func TestCSRPercentileResolvesOncePerFilterSet(t *testing.T) {
	var recs []EdgeRecord
	for src := int64(1); src <= 60; src++ {
		for dst := int64(100); dst < 100+src; dst++ {
			recs = append(recs, EdgeRecord{SrcID: src, DstID: dst, Kind: "calls", Confidence: "high"})
		}
	}
	c, err := NewCSRGraph(1, recs)
	if err != nil {
		t.Fatal(err)
	}
	want := func(pct float64, dir Direction) int {
		var d []int
		for _, id := range c.nodeToID {
			if v := c.Degree(id, dir); v > 0 {
				d = append(d, v)
			}
		}
		sort.Ints(d)
		v := d[max(1, int(float64(len(d))*pct))-1]
		return max(v, minHubDegree)
	}
	queries := []struct {
		pct float64
		dir Direction
	}{{0.5, Outgoing}, {0.99, Outgoing}, {0.9, Outgoing}, {0.99, Incoming}, {0.99, Both}, {0.5, Both}}
	for round := 0; round < 2; round++ {
		for _, q := range queries {
			got, err := c.hubLimit(Query{HubPercentile: q.pct, Direction: q.dir}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != want(q.pct, q.dir) {
				t.Errorf("percentile %v dir %v = %d, want %d", q.pct, q.dir, got, want(q.pct, q.dir))
			}
		}
	}
	if n := len(c.hubLimits); n != len(queries) {
		t.Errorf("resolved %d limits for %d distinct queries asked twice, want %d", n, len(queries), len(queries))
	}
}

func TestLoadCSRReadsTheEdgesOnce(t *testing.T) {
	ctx := context.Background()
	g := build(t, []tedge{
		e(1, 2), e(1, 3).withConf(model.ConfidenceMedium), e(2, 4), e(3, 4).withConf(model.ConfidenceLow),
		e(4, 5), e(5, 1), e(5, 2), e(6, 6),
	})
	var runID int64
	if err := g.db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	before := csrEdgeScans.Load()
	got, err := g.LoadCSR(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if n := csrEdgeScans.Load() - before; n != 1 {
		t.Errorf("LoadCSR scanned the edges %d times, want 1", n)
	}
	rows, err := g.db.QueryContext(ctx, `SELECT src_id, dst_id, kind, confidence FROM edges_v WHERE index_run_id = ?`, runID)
	if err != nil {
		t.Fatal(err)
	}
	var recs []EdgeRecord
	for rows.Next() {
		var r EdgeRecord
		if err := rows.Scan(&r.SrcID, &r.DstID, &r.Kind, &r.Confidence); err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	_ = rows.Close()
	want, err := NewCSRGraph(runID, recs)
	if err != nil {
		t.Fatal(err)
	}
	if got.NodeCount() != want.NodeCount() || got.EdgeCount() != want.EdgeCount() {
		t.Fatalf("nodes/edges %d/%d, want %d/%d", got.NodeCount(), got.EdgeCount(), want.NodeCount(), want.EdgeCount())
	}
	hops := func(c *CSRGraph, id int64) []string {
		n := c.idToNode[id]
		var out []string
		for _, e := range c.outEdges[c.outOffsets[n]:c.outOffsets[n+1]] {
			out = append(out, fmt.Sprintf("%d %s %s", c.nodeToID[e.Target], c.Kind(e), c.Confidence(e)))
		}
		sort.Strings(out)
		return out
	}
	for _, id := range want.nodeToID {
		for _, dir := range []Direction{Outgoing, Incoming, Both} {
			if got.Degree(id, dir) != want.Degree(id, dir) {
				t.Errorf("node %d dir %v: degree %d, want %d", id, dir, got.Degree(id, dir), want.Degree(id, dir))
			}
		}
		if g, w := hops(got, id), hops(want, id); !slices.Equal(g, w) {
			t.Errorf("node %d out-edges %v, want %v", id, g, w)
		}
	}
}

// TestCSREdgeIsEightBytes: an edge holds its kind and confidence as byte
// indices into the snapshot's tables, and reads back the strings it was
// built from.
func TestCSREdgeIsEightBytes(t *testing.T) {
	if s := unsafe.Sizeof(CSREdge{}); s != 8 {
		t.Errorf("CSREdge is %d bytes, want 8", s)
	}
	recs := []EdgeRecord{
		{SrcID: 1, DstID: 2, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact},
		{SrcID: 1, DstID: 3, Kind: model.EdgeImplements, Confidence: model.ConfidenceLow},
		{SrcID: 3, DstID: 2, Kind: model.EdgeCalls, Confidence: model.ConfidenceMedium},
	}
	c, err := NewCSRGraph(1, recs)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, id := range []int64{1, 3} {
		n := c.idToNode[id]
		for _, e := range c.outEdges[c.outOffsets[n]:c.outOffsets[n+1]] {
			got = append(got, fmt.Sprintf("%d>%d %s %s", id, c.nodeToID[e.Target], c.Kind(e), c.Confidence(e)))
		}
	}
	want := []string{"1>2 CALLS exact", "1>3 IMPLEMENTS low", "3>2 CALLS medium"}
	for i := range want {
		want[i] = strings.NewReplacer("CALLS", string(model.EdgeCalls), "IMPLEMENTS", string(model.EdgeImplements)).Replace(want[i])
	}
	if !slices.Equal(got, want) {
		t.Errorf("edges %v, want %v", got, want)
	}
}
