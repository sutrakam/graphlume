package graph

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// capFixture: root 1 reaches a1..a5 (ids 11..15) at depth 1. Each a reaches
// two filler nodes and then the target 1000 at depth 2; the fillers have
// lower ids, so they are read before the target. Node 2000 is one hop past
// the target, at depth 3.
func capFixture(t *testing.T) *Graph {
	t.Helper()
	var edges []tedge
	filler := int64(100)
	for a := int64(11); a <= 15; a++ {
		edges = append(edges, e(1, a), e(a, filler), e(a, filler+1), e(a, 1000))
		filler += 2
	}
	edges = append(edges, e(1000, 2000))
	g := build(t, edges)
	// Depth 1 fills six of the eight slots, so the cap is reached while depth
	// 2 is read, before the target is.
	g.pathsCap = 8
	return g
}

// TestPathsReportsTheNodeCap: the search stopped at its node cap and returned
// nil, nil, which a caller reads as "no route". It now returns
// ErrPathsTruncated, through every entry point.
func TestPathsReportsTheNodeCap(t *testing.T) {
	g := capFixture(t)
	ctx := context.Background()

	paths, err := g.Paths(ctx, 1, 2000, 10, 5)
	if !errors.Is(err, ErrPathsTruncated) {
		t.Fatalf("Paths = %v, %v; want ErrPathsTruncated", paths, err)
	}
	if paths != nil {
		t.Errorf("paths = %v alongside the truncation, want none", paths)
	}
	if _, err := g.PathsMatchingVia(ctx, 1, 2000, 11, 10, 5, nil, "", nil); !errors.Is(err, ErrPathsTruncated) {
		t.Errorf("PathsMatchingVia err = %v, want ErrPathsTruncated", err)
	}
	if _, err := g.PathsThrough(ctx, 1, []int64{2000}, 11, 10, 5, nil, "", nil); !errors.Is(err, ErrPathsTruncated) {
		t.Errorf("PathsThrough err = %v, want ErrPathsTruncated", err)
	}
}

// TestPathsFindsEveryShortestRouteAtTheCap: when the cap is reached on the
// level that holds the target, the search used to stop partway through that
// level, returning no route or only the shortest routes read so far. The
// target and its predecessors are still recorded past the cap, so every
// shortest route is returned.
func TestPathsFindsEveryShortestRouteAtTheCap(t *testing.T) {
	g := capFixture(t)
	paths, err := g.Paths(context.Background(), 1, 1000, 10, 5)
	if err != nil {
		t.Fatalf("Paths: %v", err)
	}
	want := [][]int64{{1, 11, 1000}, {1, 12, 1000}, {1, 13, 1000}, {1, 14, 1000}, {1, 15, 1000}}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}
