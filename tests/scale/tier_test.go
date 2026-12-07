package scale

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The large tier: GRAPHLUME_SCALE_TIER=large (see largeTier). These tests run
// at every size, and check their answers at every size; the time and memory
// budgets below are checked only in the large tier, where they were set, so
// the CI run stays fast and a shared runner's noise at 150 files is not read
// as a regression. Run it with:
//
//	GRAPHLUME_SCALE_TIER=large go test ./tests/scale/ -v -timeout 120m -run LargeTier

// tierBudget fails the test when the large tier's budget is exceeded, and
// only logs the figure otherwise.
func tierBudget(t *testing.T, what string, m measurement, b budget, units int) {
	t.Helper()
	if !largeTier {
		t.Logf("%-34s %10s  (budget checked in the large tier only)", what, m.elapsed.Round(time.Microsecond))
		return
	}
	requireWithin(t, what, m, b, units)
}

// tierRetained is requireRetainedUnder in the large tier only.
func tierRetained(t *testing.T, what string, m measurement, limit int64) {
	t.Helper()
	t.Logf("%-34s retained %s", what, signedBytes(m.retained))
	if largeTier {
		requireRetainedUnder(t, what, m, limit)
	}
}

// TestLargeTierWalkAndIncrementalRefresh: discovery over the whole tree, and
// a refresh after a handful of edits, which walks and diffs every file but
// parses only the edited ones.
func TestLargeTierWalkAndIncrementalRefresh(t *testing.T) {
	n := *flagSourceFiles
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	sourceTree(t, root, n)
	graphlume(t, root, "init")
	graphlume(t, root, "index")

	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	walker, err := fs.NewWalker(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	m := measure(func() {
		files, err := walker.Walk(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		found = len(files)
	})
	if found < n {
		t.Errorf("the walk found %d files of the %d generated", found, n)
	}
	// 2s fixed, 300µs per file: 17s at 50,000 files.
	tierBudget(t, "walk", m, budget{fixed: 2 * time.Second, perUnit: 300 * time.Microsecond}, n)
	tierRetained(t, "walk", m, 64<<20)

	symbols := func() int {
		var status struct {
			Symbols int `json:"symbols"`
		}
		raw := graphlume(t, root, "--json", "status")
		if err := json.Unmarshal([]byte(raw), &status); err != nil {
			t.Fatalf("status --json: %v\n%s", err, raw)
		}
		return status.Symbols
	}
	before := symbols()

	// Ten edits, each adding one function to a source file.
	const edits = 10
	edited := 0
	for i := 0; i < n && edited < edits; i++ {
		if i%10 == 9 {
			continue // a test file
		}
		p := filepath.Join(root, fmt.Sprintf("svc%03d", i/20), fmt.Sprintf("unit%d.go", i))
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(f, "\nfunc added%d() int { return %d }\n", i, i); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		edited++
	}
	m = measure(func() { graphlume(t, root, "index") })
	if got := symbols(); got != before+edited {
		t.Errorf("after %d edits that each add a function the index holds %d symbols, want %d", edited, got, before+edited)
	}
	// 5s fixed, 500µs per file: 30s at 50,000 files. The refresh walks and
	// diffs every file, so it is linear in the tree, with a small slope.
	tierBudget(t, "incremental refresh, 10 edits", m, budget{fixed: 5 * time.Second, perUnit: 500 * time.Microsecond}, n)
	tierRetained(t, "incremental refresh, 10 edits", m, 512<<20)
}

// TestLargeTierCSRAndPaths: the in-memory graph snapshot's load time and
// size, and path searches answered from it, which must be the SQL search's
// answers exactly.
func TestLargeTierCSRAndPaths(t *testing.T) {
	ctx := context.Background()
	spec := fixtureSpec(*flagSymbols)
	spec.Path = filepath.Join(t.TempDir(), "index.db")
	_, runID, info := captest.BuildSynthetic(t, spec)
	db, err := store.Open(ctx, store.Options{Path: spec.Path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sqlG, csrG := graph.New(db), graph.New(db, graph.WithCSR())

	var c *graph.CSRGraph
	m := measure(func() {
		var err error
		if c, err = sqlG.LoadCSR(ctx, runID); err != nil {
			t.Fatal(err)
		}
	})
	if int64(c.EdgeCount()) != info.Edges {
		t.Errorf("the snapshot holds %d edges, the index %d", c.EdgeCount(), info.Edges)
	}
	// 2s fixed, 10µs per edge.
	tierBudget(t, "LoadCSR", m, budget{fixed: 2 * time.Second, perUnit: 10 * time.Microsecond}, int(info.Edges))
	// What the snapshot keeps: two 8-byte edges per edge, and per node an
	// id, two offsets and a map entry; 16 MB for the rest.
	tierRetained(t, "LoadCSR (the snapshot)", m, info.Edges*24+int64(c.NodeCount())*96+16<<20)
	runtime.KeepAlive(c)

	if err := csrG.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	queries := []struct {
		name    string
		kinds   []model.EdgeKind
		minConf model.Confidence
	}{
		{name: "any edge"},
		{name: "calls only", kinds: []model.EdgeKind{model.EdgeCalls}},
		{name: "high or better", minConf: model.ConfidenceHigh},
	}
	for _, q := range queries {
		var fromSQL, fromCSR [][]int64
		mSQL := measure(func() {
			var err error
			if fromSQL, err = sqlG.PathsMatchingVia(ctx, info.TargetOrdinary, 0, info.TargetHub, 3, 6, q.kinds, q.minConf, nil); err != nil {
				t.Fatalf("%s: sql paths: %v", q.name, err)
			}
		})
		mCSR := measure(func() {
			var err error
			if fromCSR, err = csrG.PathsMatchingVia(ctx, info.TargetOrdinary, 0, info.TargetHub, 3, 6, q.kinds, q.minConf, nil); err != nil {
				t.Fatalf("%s: csr paths: %v", q.name, err)
			}
		})
		if !slices.EqualFunc(fromCSR, fromSQL, slices.Equal[[]int64]) {
			t.Errorf("%s: paths from the snapshot %v, from SQL %v", q.name, fromCSR, fromSQL)
		}
		t.Logf("%-34s sql %s, csr %s", "paths, "+q.name, mSQL.elapsed.Round(time.Microsecond), mCSR.elapsed.Round(time.Microsecond))
		// 1s fixed, 5µs per symbol, for either reading of the edges.
		b := budget{fixed: time.Second, perUnit: 5 * time.Microsecond}
		tierBudget(t, "paths (sql), "+q.name, mSQL, b, info.Symbols)
		tierBudget(t, "paths (csr), "+q.name, mCSR, b, info.Symbols)
		tierRetained(t, "paths (csr), "+q.name, mCSR, 64<<20)
	}
}
