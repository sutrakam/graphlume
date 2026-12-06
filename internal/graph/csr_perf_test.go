package graph

import (
	"sort"
	"testing"
)

func TestCSRPercentileSortsDegreesOncePerDirection(t *testing.T) {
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
			d = append(d, c.Degree(id, dir))
		}
		sort.Ints(d)
		v := d[int(float64(len(d)-1)*pct)]
		return max(v, minHubDegree)
	}
	for _, q := range []struct {
		pct float64
		dir Direction
	}{{0.5, Outgoing}, {0.99, Outgoing}, {0.9, Outgoing}, {0.99, Incoming}, {0.99, Both}, {0.5, Both}} {
		if got := c.calculatePercentileDegree(q.pct, q.dir); got != want(q.pct, q.dir) {
			t.Errorf("percentile %v dir %v = %d, want %d", q.pct, q.dir, got, want(q.pct, q.dir))
		}
	}
	if n := c.degreeSorts.Load(); n != 3 {
		t.Errorf("sorted %d degree arrays for 6 queries over 3 directions, want 3", n)
	}
}
