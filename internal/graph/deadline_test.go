package graph

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestTraverseStopsAtSoftDeadline: a walk whose soft deadline has passed returns
// what it reached, marked truncated with the reason "deadline", not an error.
func TestTraverseStopsAtSoftDeadline(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(2, 3), e(3, 4)})

	res, err := g.Traverse(context.Background(), Query{
		Roots: []int64{1}, MaxDepth: 10, Deadline: time.Now().Add(-time.Millisecond),
	})
	if err != nil {
		t.Fatalf("traverse: %v", err)
	}
	if !res.Truncated || !strings.HasPrefix(res.TruncatedReason, "deadline") {
		t.Fatalf("Truncated=%v reason=%q, want truncated with reason deadline", res.Truncated, res.TruncatedReason)
	}
	if got := ids(res.Nodes); !equalIDs(got, []int64{1}) {
		t.Fatalf("nodes = %v, want the root only", got)
	}
}

func TestTraverseFutureDeadlineChangesNothing(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(2, 3)})
	res, err := g.Traverse(context.Background(), Query{
		Roots: []int64{1}, MaxDepth: 10, Deadline: time.Now().Add(time.Hour),
	})
	if err != nil || res.Truncated || len(res.Nodes) != 3 {
		t.Fatalf("res=%+v err=%v, want the full untruncated walk", res, err)
	}
}

func TestSoftDeadline(t *testing.T) {
	if !SoftDeadline(context.Background()).IsZero() {
		t.Error("no ctx deadline must give no soft deadline")
	}
	dl := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), dl)
	defer cancel()
	if got := SoftDeadline(ctx); !got.Equal(dl.Add(-DeadlineMargin)) {
		t.Errorf("soft = %v, want %v", got, dl.Add(-DeadlineMargin))
	}
	short, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if !SoftDeadline(short).IsZero() {
		t.Error("a context shorter than the margin keeps only its hard deadline")
	}
}
