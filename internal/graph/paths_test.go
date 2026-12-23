package graph

import (
	"context"
	"github.com/sutrakam/graphlume/pkg/model"
	"reflect"
	"testing"
)

func TestPathsLinearChain(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(2, 3), e(3, 4)})

	got, err := g.Paths(context.Background(), 1, 4, 10, 5)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	want := [][]int64{{1, 2, 3, 4}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
}

func TestPathsDiamondReturnsBothRoutes(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(1, 3), e(2, 4), e(3, 4)})

	got, err := g.Paths(context.Background(), 1, 4, 10, 5)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	want := [][]int64{{1, 2, 4}, {1, 3, 4}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
}

func TestPathsRespectsMaxPaths(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(1, 3), e(1, 4), e(2, 5), e(3, 5), e(4, 5)})

	got, err := g.Paths(context.Background(), 1, 5, 2, 5)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d paths, want the requested 2", len(got))
	}
}

func TestPathsRespectsMaxDepth(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(2, 3), e(3, 4)})

	got, err := g.Paths(context.Background(), 1, 4, 10, 2)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("paths = %v, want none: 4 is three hops away", got)
	}
}

func TestPathsUnreachable(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(10, 11)})

	got, err := g.Paths(context.Background(), 1, 11, 10, 5)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("paths = %v, want none", got)
	}
}

func TestPathsSameNode(t *testing.T) {
	g := build(t, []tedge{e(1, 2)})

	got, err := g.Paths(context.Background(), 1, 1, 10, 5)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if !reflect.DeepEqual(got, [][]int64{{1}}) {
		t.Fatalf("paths = %v, want [[1]]", got)
	}
}

// TestPathsCycleTerminates: the backward walk over the layered predecessor DAG
// must not be able to loop, however cyclic the underlying graph is.
func TestPathsCycleTerminates(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(2, 3), e(3, 1), e(3, 4), e(4, 2)})

	got, err := g.Paths(context.Background(), 1, 4, 10, 10)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	want := [][]int64{{1, 2, 3, 4}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
}

// TestPathsIgnoresLongerRoutes documents the shortest-paths-only bound
// explicitly, so a caller reading the test knows what is missing.
func TestPathsIgnoresLongerRoutes(t *testing.T) {
	// 1 -> 4 directly, and 1 -> 2 -> 3 -> 4 the long way round.
	g := build(t, []tedge{e(1, 4), e(1, 2), e(2, 3), e(3, 4)})

	got, err := g.Paths(context.Background(), 1, 4, 10, 5)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	want := [][]int64{{1, 4}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want only the shortest route %v", got, want)
	}
}

// TestPathsParallelEdgesDoNotDuplicate: two edge kinds between the same pair
// describe one route, not two.
func TestPathsParallelEdgesDoNotDuplicate(t *testing.T) {
	g := build(t, []tedge{
		e(1, 2),
		e(1, 2).withKind("REFERENCES"),
		e(2, 3),
	})

	got, err := g.Paths(context.Background(), 1, 3, 10, 5)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	want := [][]int64{{1, 2, 3}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
}

func TestPathsCancellationMidWalk(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(2, 3), e(3, 4), e(4, 5)})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.afterLevel = func(depth int) {
		if depth == 1 {
			cancel()
		}
	}

	if _, err := g.Paths(ctx, 1, 5, 10, 10); err == nil {
		t.Fatal("want a context error, got nil")
	}
}

func TestPathsMatchingExclusion(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(1, 3), e(2, 4), e(3, 4)})

	got, err := g.PathsMatching(context.Background(), 1, 4, 10, 5, nil, "", func(id int64) bool {
		return id == 2
	})
	if err != nil {
		t.Fatalf("paths matching: %v", err)
	}
	want := [][]int64{{1, 3, 4}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths matching = %v, want %v", got, want)
	}
}

// Two diamonds in series: 1 -> {2,3} -> 4 -> {5,6} -> 7. Waypoints pick one
// branch of each, in order; a waypoint order the graph cannot honour, or a
// route longer than maxDepth, yields nothing.
func TestPathsThroughWaypointsInOrder(t *testing.T) {
	g := build(t, []tedge{e(1, 2), e(1, 3), e(2, 4), e(3, 4), e(4, 5), e(4, 6), e(5, 7), e(6, 7)})
	ctx := context.Background()

	got, err := g.PathsThrough(ctx, 1, []int64{3, 6}, 7, 10, 10, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{1, 3, 4, 6, 7}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("through 3 then 6 = %v, want %v", got, want)
	}

	got, err = g.PathsThrough(ctx, 1, []int64{6, 3}, 7, 10, 10, nil, "", nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("waypoints in an order the graph cannot follow = %v (%v), want none", got, err)
	}

	got, err = g.PathsThrough(ctx, 1, []int64{3, 6}, 7, 10, 3, nil, "", nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("a 4-hop route under maxDepth 3 = %v (%v), want none", got, err)
	}

	got, err = g.PathsThrough(ctx, 1, nil, 7, 10, 10, nil, "", nil)
	if err != nil || len(got) != 4 {
		t.Fatalf("no waypoints: %d routes (%v), want all 4 shortest", len(got), err)
	}

	if _, err := g.PathsThrough(ctx, 1, []int64{2, 3, 4, 5, 6}, 7, 10, 10, nil, "", nil); err == nil {
		t.Error("more than MaxWaypoints was accepted")
	}
}

// A call to an interface method runs the implementing method, and IMPLEMENTS
// points the other way. With no kinds named, a route crosses it; naming kinds
// asks for exactly those and does not.
func TestPathsCrossAnInterfaceToItsImplementation(t *testing.T) {
	// 1 calls 2 (interface method); 3 implements 2; 3 reaches 4 (a table).
	g := build(t, []tedge{e(1, 2), e(3, 2).withKind(model.EdgeImplements), e(3, 4)})
	got, err := g.Paths(context.Background(), 1, 4, 10, 6)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if want := [][]int64{{1, 2, 3, 4}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
	got, err = g.PathsMatching(context.Background(), 1, 4, 10, 6, []model.EdgeKind{model.EdgeCalls}, "", nil)
	if err != nil {
		t.Fatalf("paths: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("a route over CALLS only crossed an interface: %v", got)
	}
}

// A one-hop name match must not hide a three-hop chain of compiler-proven
// calls: PathsStrongest returns the proven route, names the confidence it
// holds, and keeps the shorter weak route so a caller can say it exists.
func TestPathsStrongestPrefersDeeperExactRoute(t *testing.T) {
	edges := []tedge{
		e(1, 4).withConf(model.ConfidenceLow),
		e(1, 2).withConf(model.ConfidenceExact),
		e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
	}
	for name, g := range map[string]*Graph{"sql": build(t, edges), "csr": nil} {
		if g == nil {
			g = New(build(t, edges).db, WithCSR())
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			short, err := g.PathsCounted(ctx, 1, 4, 10, 6, nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := [][]int64{{1, 4}}; !reflect.DeepEqual(short.Paths, want) || short.Strongest != model.ConfidenceLow {
				t.Fatalf("shortest = %v (strongest %q), want %v at low", short.Paths, short.Strongest, want)
			}

			got, err := g.PathsStrongest(ctx, 1, 4, 10, 6, nil, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := [][]int64{{1, 2, 3, 4}}; !reflect.DeepEqual(got.Paths, want) {
				t.Fatalf("strongest routes = %v, want the proven %v", got.Paths, want)
			}
			if got.Floor != model.ConfidenceExact || got.Strongest != model.ConfidenceExact {
				t.Fatalf("floor %q strongest %q, want exact for both", got.Floor, got.Strongest)
			}
			if got.Weaker == nil || !reflect.DeepEqual(got.Weaker.Paths, [][]int64{{1, 4}}) || got.Weaker.Strongest != model.ConfidenceLow {
				t.Fatalf("weaker = %+v, want the one-hop low route reported", got.Weaker)
			}
		})
	}
}

// The strongest tier that has a route wins, not only exact: high beats a
// shorter medium, and a floor the caller set is never searched below.
func TestPathsStrongestTiers(t *testing.T) {
	g := build(t, []tedge{
		e(1, 9).withConf(model.ConfidenceMedium),
		e(1, 2).withConf(model.ConfidenceHigh),
		e(2, 9).withConf(model.ConfidenceHigh),
		e(1, 5).withConf(model.ConfidenceLow),
		e(5, 6).withConf(model.ConfidenceLow),
	})
	ctx := context.Background()
	got, err := g.PathsStrongest(ctx, 1, 9, 10, 6, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{1, 2, 9}}; !reflect.DeepEqual(got.Paths, want) || got.Floor != model.ConfidenceHigh {
		t.Fatalf("routes = %v floor %q, want %v at high", got.Paths, got.Floor, want)
	}
	// Nothing stronger than the shortest: the answer is PathsCounted's.
	same, err := g.PathsStrongest(ctx, 1, 6, 10, 6, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{1, 5, 6}}; !reflect.DeepEqual(same.Paths, want) || same.Floor != "" || same.Weaker != nil {
		t.Fatalf("routes = %v floor %q weaker %v, want %v with no floor", same.Paths, same.Floor, same.Weaker, want)
	}
	// The stronger route must still fit the hop bound.
	bounded, err := g.PathsStrongest(ctx, 1, 9, 10, 1, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{1, 9}}; !reflect.DeepEqual(bounded.Paths, want) || bounded.Floor != "" {
		t.Fatalf("routes = %v floor %q, want %v: the high route is two hops", bounded.Paths, bounded.Floor, want)
	}
	// Unreachable stays unreachable, with no error.
	none, err := g.PathsStrongest(ctx, 9, 1, 10, 6, nil, "", nil)
	if err != nil || len(none.Paths) != 0 {
		t.Fatalf("routes = %v, err %v, want none", none.Paths, err)
	}
}

// A tie at the shortest length is one search: the strongest tied route's
// confidence is known without looking further.
func TestPathsStrongestOfTiedShortestRoutes(t *testing.T) {
	g := build(t, []tedge{
		e(1, 2).withConf(model.ConfidenceLow), e(2, 4).withConf(model.ConfidenceExact),
		e(1, 3).withConf(model.ConfidenceExact), e(3, 4).withConf(model.ConfidenceExact),
	})
	got, err := g.PathsStrongest(context.Background(), 1, 4, 10, 6, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{1, 2, 4}, {1, 3, 4}}; !reflect.DeepEqual(got.Paths, want) {
		t.Fatalf("routes = %v, want both tied routes %v", got.Paths, want)
	}
	if got.Strongest != model.ConfidenceExact || got.Floor != "" {
		t.Fatalf("strongest %q floor %q, want exact and no floor", got.Strongest, got.Floor)
	}
}

// Through a waypoint, each leg prefers its proven route too.
func TestPathsThroughStrongestLegs(t *testing.T) {
	g := build(t, []tedge{
		e(1, 3).withConf(model.ConfidenceLow),
		e(1, 2).withConf(model.ConfidenceExact), e(2, 3).withConf(model.ConfidenceExact),
		e(3, 4).withConf(model.ConfidenceExact),
	})
	ctx := context.Background()
	got, stronger, err := g.PathsThroughStrongest(ctx, 1, []int64{3}, 4, 10, 6, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{1, 2, 3, 4}}; !reflect.DeepEqual(got, want) || !stronger {
		t.Fatalf("routes = %v stronger %v, want %v through the proven leg", got, stronger, want)
	}
	// With only two hops allowed the proven legs no longer fit: the shortest do.
	got, stronger, err = g.PathsThroughStrongest(ctx, 1, []int64{3}, 4, 10, 2, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]int64{{1, 3, 4}}; !reflect.DeepEqual(got, want) || stronger {
		t.Fatalf("routes = %v stronger %v, want the shortest %v", got, stronger, want)
	}
}
