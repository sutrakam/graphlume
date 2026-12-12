package registry

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func adjCaller(t *testing.T, r *Registry, runID int64, dsts map[string]int64, calls ...string) {
	t.Helper()
	b := []model.Symbol{{ID: -1, Kind: model.KindFunction, Name: "Caller", FQN: "b.go:Caller",
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 4}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	var edges []model.Edge
	for i, name := range calls {
		edges = append(edges, model.Edge{SrcID: -1, DstID: dsts[name], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "b.go", Range: model.Range{Start: model.Position{Line: 2 + i}},
				Source: model.SourceSourceCode, Detail: "t"}})
	}
	if err := r.ReplaceFile(context.Background(), runID, &model.File{Path: "b.go", Language: "go", ContentHash: "bx"}, b, edges); err != nil {
		t.Fatal(err)
	}
	dsts["Caller"] = b[0].ID
}

// A write that moves the run's mutation sequence is never answered from the
// entries read before it.
func TestAdjacencyCacheInvalidatesOnMutation(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	first, err := r.EdgesInto(ctx, runID, []int64{ids["Save"]}, model.EdgeCalls)
	if err != nil || len(first) != 1 {
		t.Fatalf("Save callers = %d, %v; want 1", len(first), err)
	}
	// Save loses its caller.
	adjCaller(t, r, runID, ids, "Keep")
	again, err := r.EdgesInto(ctx, runID, []int64{ids["Save"]}, model.EdgeCalls)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Errorf("a cached answer survived a write: %d callers", len(again))
	}
	// And gains one again, from the other direction too.
	adjCaller(t, r, runID, ids, "Save", "Keep")
	out, err := r.EdgesFrom(ctx, runID, []int64{ids["Caller"]}, model.EdgeCalls)
	if err != nil || len(out) != 2 {
		t.Errorf("Caller callees = %d, %v; want 2", len(out), err)
	}
}

// The cache serves a repeat read from memory; a different kind set, direction
// or an unseen id is a miss.
func TestAdjacencyCacheHits(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	read := func(f func(context.Context, int64, []int64, ...model.EdgeKind) ([]model.Edge, error), id int64, kinds ...model.EdgeKind) []model.Edge {
		t.Helper()
		es, err := f(ctx, runID, []int64{id}, kinds...)
		if err != nil {
			t.Fatal(err)
		}
		return es
	}
	a := read(r.EdgesInto, ids["Save"], model.EdgeCalls)
	b := read(r.EdgesInto, ids["Save"], model.EdgeCalls)
	if got := r.adj.loads.Load(); got != 1 {
		t.Errorf("two identical reads made %d loads, want 1", got)
	}
	if !reflect.DeepEqual(a, b) || len(a) != 1 {
		t.Errorf("repeat read differs: %+v vs %+v", a, b)
	}
	read(r.EdgesInto, ids["Save"], model.EdgeCalls, model.EdgeReferences)
	read(r.EdgesFrom, ids["Save"], model.EdgeCalls)
	read(r.EdgesInto, ids["Keep"], model.EdgeCalls)
	if got := r.adj.loads.Load(); got != 4 {
		t.Errorf("a new kind set, direction and id made %d loads in all, want 4", got)
	}
	// The kinds' order is not part of the question.
	read(r.EdgesInto, ids["Save"], model.EdgeReferences, model.EdgeCalls)
	if got := r.adj.loads.Load(); got != 4 {
		t.Errorf("reordered kinds missed: %d loads, want 4", got)
	}
	// A caller that edits what it was given cannot reach the cache.
	a[0].Evidence.FilePath = "mutated"
	if c := read(r.EdgesInto, ids["Save"], model.EdgeCalls); c[0].Evidence.FilePath != "b.go" {
		t.Errorf("the cache returned its own storage: %q", c[0].Evidence.FilePath)
	}
}

// Whatever mix of cached and missing ids a frontier holds, the answer is the
// one the SQL gives: same rows, same order, duplicates kept.
func TestAdjacencyCacheMatchesSQL(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	frontiers := [][]int64{
		{ids["Save"]},
		{ids["Keep"], ids["Save"]},
		{ids["Caller"], ids["Save"], ids["Load"], ids["Keep"]},
		{ids["Save"], ids["Save"], ids["Keep"]},
		{ids["Load"]},
		{9999999},
	}
	for round := 0; round < 2; round++ { // the second round is all hits
		for _, f := range frontiers {
			for _, kinds := range [][]model.EdgeKind{{model.EdgeCalls}, {model.EdgeCalls, model.EdgeReferences}} {
				for _, dir := range []adjDir{adjFrom, adjInto} {
					q := edgesFromSQL
					if dir == adjInto {
						q = edgesIntoSQL
					}
					want, err := r.edgesTouching(ctx, q, runID, f, kinds)
					if err != nil {
						t.Fatal(err)
					}
					got, err := r.cachedEdges(ctx, dir, q, runID, f, kinds)
					if err != nil {
						t.Fatal(err)
					}
					// Duplicated ids repeat rows in SQL as well.
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("round %d dir %d frontier %v kinds %v:\n got %+v\nwant %+v", round, dir, f, kinds, got, want)
					}
				}
			}
		}
	}
}

// A write that does not move the sequence is outside the contract (the
// pipeline passes announce themselves with MarkMutated); once announced, the
// next read reloads.
func TestAdjacencyCacheFollowsMarkMutated(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	if es, _ := r.EdgesInto(ctx, runID, []int64{ids["Load"]}, model.EdgeCalls); len(es) != 0 {
		t.Fatalf("Load has %d callers", len(es))
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence,
		evidence_file, evidence_line, evidence_col, source, detail) VALUES (?, ?, ?, 'CALLS', 'high', 'b.go', 3, 0, 'source_code', 't')`,
		runID, ids["Caller"], ids["Load"]); err != nil {
		t.Fatal(err)
	}
	r.MarkMutated(ctx, runID)
	es, err := r.EdgesInto(ctx, runID, []int64{ids["Load"]}, model.EdgeCalls)
	if err != nil || len(es) != 1 {
		t.Errorf("after MarkMutated Load has %d callers, %v; want 1", len(es), err)
	}
}

// An index with no edges answers empty, and the empty answer is cached.
func TestAdjacencyCacheEmptyGraph(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		for _, f := range []func(context.Context, int64, []int64, ...model.EdgeKind) ([]model.Edge, error){r.EdgesFrom, r.EdgesInto} {
			es, err := f(ctx, run.ID, []int64{1, 2, 3}, model.EdgeCalls)
			if err != nil || len(es) != 0 {
				t.Fatalf("empty run answered %v, %v", es, err)
			}
		}
	}
	if got := r.adj.loads.Load(); got != 2 {
		t.Errorf("empty answers were not cached: %d loads, want 2", got)
	}
	if es, err := r.EdgesFrom(ctx, run.ID, nil, model.EdgeCalls); es != nil || err != nil {
		t.Errorf("no ids: %v, %v", es, err)
	}
	// A run that does not exist reads as empty, as before, and caches nothing.
	if es, err := r.EdgesInto(ctx, 987654, []int64{1}, model.EdgeCalls); es != nil || err != nil {
		t.Errorf("unknown run: %v, %v", es, err)
	}
	if r.adj.runID == 987654 {
		t.Error("an unknown run took the cache")
	}
}

// A second run never answers from the first, and going back reloads.
func TestAdjacencyCacheRunSwap(t *testing.T) {
	ctx := context.Background()
	r, runA, ids := inplaceFixture(t)
	if es, _ := r.EdgesInto(ctx, runA, []int64{ids["Save"]}, model.EdgeCalls); len(es) != 1 {
		t.Fatalf("run A: %d callers", len(es))
	}
	runB, err := r.BeginRun(ctx, "auto", "rev2")
	if err != nil {
		t.Fatal(err)
	}
	// Same ids asked of a run that holds none of those edges.
	if es, err := r.EdgesInto(ctx, runB.ID, []int64{ids["Save"]}, model.EdgeCalls); err != nil || len(es) != 0 {
		t.Fatalf("run B answered %d edges from run A's cache, %v", len(es), err)
	}
	if r.adj.runID != runB.ID {
		t.Errorf("cache is at run %d, want %d", r.adj.runID, runB.ID)
	}
	before := r.adj.loads.Load()
	if es, _ := r.EdgesInto(ctx, runA, []int64{ids["Save"]}, model.EdgeCalls); len(es) != 1 {
		t.Errorf("back on run A: %d callers, want 1", len(es))
	}
	if r.adj.loads.Load() != before+1 {
		t.Error("run A was not reloaded after the swap")
	}
}

// A reader whose sequence is older than the cache's reads around it rather
// than rewinding it.
func TestAdjacencyCacheDoesNotRewind(t *testing.T) {
	var c adjacencyCache
	if !c.admit(1, 5) {
		t.Fatal("first sequence refused")
	}
	if !c.admit(1, 5) {
		t.Fatal("same sequence refused")
	}
	if c.admit(1, 4) {
		t.Error("an older sequence was admitted")
	}
	if c.seq != 5 {
		t.Errorf("cache rewound to %d", c.seq)
	}
	if !c.admit(1, 6) || c.seq != 6 {
		t.Error("a newer sequence did not advance the cache")
	}
	// A load that began at 6 and ends after the cache moved on is dropped.
	c.admit(1, 7)
	c.store(1, 6, adjFrom, "calls", map[int64][]model.Edge{1: nil})
	if len(c.entries) != 0 {
		t.Error("a load from an older sequence was stored")
	}
}

// The cache holds no more than its cap, evicts the least recently used, and
// never keeps an answer bigger than the cap.
func TestAdjacencyCacheIsBounded(t *testing.T) {
	var c adjacencyCache
	c.limit = 3 * (adjacencyEntryOverhead + 10 + edgeValueBytes + 8)
	c.admit(1, 1)
	one := func(id int64) map[int64][]model.Edge {
		return map[int64][]model.Edge{id: {{ID: id, SrcID: id, Evidence: model.Evidence{FilePath: "ab", Detail: "cdef"}}}}
	}
	for id := int64(1); id <= 50; id++ {
		c.store(1, 1, adjFrom, "calls", one(id))
		if c.bytes > c.limit {
			t.Fatalf("after %d entries the cache holds %d bytes, cap %d", id, c.bytes, c.limit)
		}
	}
	if n := len(c.entries); n == 0 || n > 3 {
		t.Errorf("%d entries held, want 1..3", n)
	}
	if hit, _ := c.lookup(1, 1, adjFrom, "calls", []int64{50}); len(hit) != 1 {
		t.Error("the newest entry was evicted")
	}
	if hit, _ := c.lookup(1, 1, adjFrom, "calls", []int64{1}); len(hit) != 0 {
		t.Error("the oldest entry survived")
	}
	// Recently read entries outlive unread ones.
	c.lookup(1, 1, adjFrom, "calls", []int64{48})
	c.store(1, 1, adjFrom, "calls", one(51))
	c.store(1, 1, adjFrom, "calls", one(52))
	if hit, _ := c.lookup(1, 1, adjFrom, "calls", []int64{48}); len(hit) != 1 {
		t.Error("a just-read entry was evicted before older ones")
	}
	// Bigger than the whole cap: not kept, and nothing else is pushed out.
	big := make([]model.Edge, 64)
	held := len(c.entries)
	c.store(1, 1, adjFrom, "calls", map[int64][]model.Edge{999: big})
	if len(c.entries) != held || c.bytes > c.limit {
		t.Errorf("an oversize entry changed the cache: %d entries (was %d), %d bytes", len(c.entries), held, c.bytes)
	}
}

// Through the registry: with a small cap, reads stay correct, memory stays
// under it, and evicted ids reload.
func TestAdjacencyCacheEvictionServesCorrectRows(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	r.adj.limit = 2 * (adjacencyEntryOverhead + 5 + edgeValueBytes + 16)
	for round := 0; round < 3; round++ {
		for _, name := range []string{"Save", "Load", "Keep", "Caller"} {
			es, err := r.EdgesInto(ctx, runID, []int64{ids[name]}, model.EdgeCalls)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]int{"Save": 1, "Load": 0, "Keep": 1, "Caller": 0}[name]
			if len(es) != want {
				t.Fatalf("%s: %d callers, want %d", name, len(es), want)
			}
			if r.adj.bytes > r.adj.limit {
				t.Fatalf("cache holds %d bytes over its cap %d", r.adj.bytes, r.adj.limit)
			}
		}
	}
	if r.adj.loads.Load() <= 4 {
		t.Errorf("only %d loads: nothing was evicted and reloaded", r.adj.loads.Load())
	}
}

// Readers race a writer that flips Save's caller on and off. Every answer is
// one of the two states that existed, and once the writer stops the next
// read is the final state.
func TestAdjacencyCacheConcurrentReadersAndWriter(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	save, keep, caller := ids["Save"], ids["Keep"], ids["Caller"]
	stop := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				es, err := r.EdgesInto(ctx, runID, []int64{save, keep}, model.EdgeCalls)
				if err != nil {
					errs <- err
					return
				}
				if n := len(es); n < 1 || n > 2 {
					errs <- &countErr{n}
					return
				}
				if _, err := r.EdgesFrom(ctx, runID, []int64{caller, keep}, model.EdgeCalls); err != nil {
					errs <- err
					return
				}
			}
		}(g)
	}
	final := 0
	for i := 0; i < 40; i++ {
		if i%2 == 0 {
			adjCaller(t, r, runID, ids, "Keep")
			final = 1
		} else {
			adjCaller(t, r, runID, ids, "Save", "Keep")
			final = 2
		}
	}
	close(stop)
	wg.Wait()
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
	es, err := r.EdgesInto(ctx, runID, []int64{save, keep}, model.EdgeCalls)
	if err != nil || len(es) != final {
		t.Errorf("after the last write: %d edges, %v; want %d", len(es), err, final)
	}
}

type countErr struct{ n int }

func (e *countErr) Error() string { return "a read saw an edge count that never existed" }
