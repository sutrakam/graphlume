package graph

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestPathsFromCSRMatchSQL: a Graph that reads a CSR snapshot finds its path
// hops there instead of in SQL. Over random graphs (parallel edges, cycles,
// self-loops, hubs, isolated symbols), random kinds, confidence floors (an
// unknown one included), exclusions, waypoints and a node cap low enough to
// truncate, the routes and the errors are the SQL search's exactly.
func TestPathsFromCSRMatchSQL(t *testing.T) {
	ctx := context.Background()
	for seed := uint64(1); seed <= 60; seed++ {
		r := rand.New(rand.NewPCG(seed, 0x5eed))
		dg := genDiffGraph(r)
		g := build(t, nil, dg.nodes...)
		runID, err := g.run(ctx)
		if err != nil {
			t.Fatal(err)
		}
		insertDiffEdges(t, g.db, runID, 1, dg.edges)

		capN := 1 + r.IntN(8)
		sqlG, csrG := New(g.db), New(g.db, WithCSR())
		sqlCapped, csrCapped := New(g.db), New(g.db, WithCSR())
		sqlCapped.pathsCap, csrCapped.pathsCap = capN, capN

		anyNode := func() int64 {
			if len(dg.nodes) == 0 || r.IntN(10) == 0 {
				return 900_000
			}
			return dg.nodes[r.IntN(len(dg.nodes))]
		}
		show := func(paths [][]int64, err error) string {
			if err != nil {
				return "error: " + err.Error()
			}
			return fmt.Sprint(paths)
		}
		for i := 0; i < 25; i++ {
			from, via, to := anyNode(), int64(0), anyNode()
			if r.IntN(3) == 0 {
				via = anyNode()
			}
			maxPaths, maxDepth := r.IntN(8)-1, r.IntN(7)-1
			var kinds []model.EdgeKind
			if r.IntN(2) == 0 {
				for k := 1 + r.IntN(2); k > 0; k-- {
					kinds = append(kinds, diffKinds[r.IntN(len(diffKinds))])
				}
			}
			var minConf model.Confidence
			if x := r.IntN(8); x < 4 {
				minConf = diffConfs[x]
			} else if x == 4 {
				minConf = "bogus"
			}
			var exclude func(int64) bool
			if r.IntN(3) == 0 {
				excl := map[int64]bool{anyNode(): true}
				exclude = func(id int64) bool { return excl[id] }
			}
			for _, pair := range [][2]*Graph{{sqlG, csrG}, {sqlCapped, csrCapped}} {
				want := show(pair[0].PathsMatchingVia(ctx, from, via, to, maxPaths, maxDepth, kinds, minConf, exclude))
				got := show(pair[1].PathsMatchingVia(ctx, from, via, to, maxPaths, maxDepth, kinds, minConf, exclude))
				if got != want {
					t.Fatalf("seed %d, %d -> %d via %d, kinds %v, floor %q, cap %d:\n csr %s\n sql %s\ngraph: %s",
						seed, from, to, via, kinds, minConf, pair[0].pathsCap, got, want, dg)
				}
			}
		}
	}
}
