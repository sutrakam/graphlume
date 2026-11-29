package taint

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// equivalenceRules exercise every path the walk takes: sinks matched as a
// definition ("store.Exec") and as call text ("os.Exec"), and sanitizers.
var equivalenceRules = []Rule{
	{ID: "cmd", Severity: "critical", Sinks: []string{"os.Exec", "store.Exec"}, Sanitizers: []string{"sanit"}},
	{ID: "sql", Severity: "high", Sinks: []string{"db.Query"}, Sanitizers: []string{"escape"}},
}

// randomSubgraph builds a subgraph the walk can run on: callable definitions
// in a few files, CALLS edges of mixed confidence (cycles included), sink
// definitions, sanitizers, sink call sites and dynamic call sites, and now
// and then an edge to a definition outside the subgraph.
func randomSubgraph(r *rand.Rand) subgraph {
	n := 5 + r.Intn(60)
	files := []string{"api/a.go", "store/s.go", "lib/l.go"}
	confs := []model.Confidence{model.ConfidenceLow, model.ConfidenceMedium, model.ConfidenceHigh, model.ConfidenceExact}
	sg := subgraph{
		syms:   map[int64]Definition{},
		adj:    map[int64][]model.Edge{},
		byFile: map[string][]model.Symbol{},
	}
	for i := 1; i <= n; i++ {
		file := files[r.Intn(len(files))]
		name := fmt.Sprintf("f%d", i)
		switch r.Intn(10) {
		case 0:
			name = "Exec" // a sink definition when it lives in store/
		case 1:
			name = fmt.Sprintf("sanitize%d", i)
		case 2:
			name = fmt.Sprintf("escape%d", i)
		}
		line := i * 10
		s := model.Symbol{ID: int64(i), Kind: model.KindFunction, Name: name, FQN: file + ":" + name,
			Range: model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 8}}}
		sg.syms[s.ID] = Definition{Symbol: s, File: file}
		sg.byFile[file] = append(sg.byFile[file], s)
		switch r.Intn(6) {
		case 0:
			sg.sites = append(sg.sites, CallSite{File: file, Line: line + 2, Name: "Exec", Receiver: "os"})
		case 1:
			sg.sites = append(sg.sites, CallSite{File: file, Line: line + 3, Name: "Query", Receiver: "db"})
		case 2:
			sg.sites = append(sg.sites, CallSite{File: file, Line: line + 4, Name: "eval"})
		}
	}
	for i := 1; i <= n; i++ {
		for k := r.Intn(4); k > 0; k-- {
			dst := int64(1 + r.Intn(n))
			if r.Intn(8) == 0 {
				dst = int64(n + 1 + r.Intn(3)) // not in sg.syms: the walk skips it
			}
			sg.adj[int64(i)] = append(sg.adj[int64(i)], model.Edge{SrcID: int64(i), DstID: dst,
				Kind: model.EdgeCalls, Confidence: confs[r.Intn(len(confs))]})
		}
	}
	for k := 1 + r.Intn(4); k > 0; k-- {
		sg.sources = append(sg.sources, int64(1+r.Intn(n)))
	}
	return sg
}

// The arena walk reports exactly what the copying walk reports: findings,
// their paths and confidences, blindspots and counts, in the same order.
func TestWalkMatchesTheCopyingWalk(t *testing.T) {
	r := rand.New(rand.NewSource(20261129))
	for i := 0; i < 2000; i++ {
		sg := randomSubgraph(r)
		opts := Options{MaxCallDepth: 1 + r.Intn(6), MaxStatesPerSource: 3 + r.Intn(60), MaxSources: 1000}
		var got, want Report
		walk(context.Background(), sg, equivalenceRules, opts, &got)
		walkReference(context.Background(), sg, equivalenceRules, opts, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d (depth %d, budget %d): reports differ\n got: %+v\nwant: %+v",
				i, opts.MaxCallDepth, opts.MaxStatesPerSource, got, want)
		}
	}
}

// On a call chain, what the walk allocates per definition it visits must not
// grow with the chain's length: copying each path made it grow linearly, so
// the walk's total memory grew with the square of its depth.
func TestWalkMemoryDoesNotGrowWithPathLength(t *testing.T) {
	chain := func(n int) subgraph {
		sg := subgraph{syms: map[int64]Definition{}, adj: map[int64][]model.Edge{}, byFile: map[string][]model.Symbol{}}
		for i := 1; i <= n; i++ {
			s := model.Symbol{ID: int64(i), Kind: model.KindFunction, Name: fmt.Sprintf("f%d", i), FQN: fmt.Sprintf("a/a.go:f%d", i),
				Range: model.Range{Start: model.Position{Line: i * 10}, End: model.Position{Line: i*10 + 5}}}
			sg.syms[s.ID] = Definition{Symbol: s, File: "a/a.go"}
			if i < n {
				sg.adj[int64(i)] = []model.Edge{{SrcID: int64(i), DstID: int64(i + 1), Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh}}
			}
		}
		sg.sources = []int64{1}
		return sg
	}
	perVisit := func(n int) float64 {
		sg := chain(n)
		opts := Options{MaxCallDepth: n + 1, MaxStatesPerSource: n + 1, MaxSources: 1}
		rules := []Rule{{ID: "cmd", Severity: "critical", Sinks: []string{"os.Exec"}}}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		var rep Report
		walk(context.Background(), sg, rules, opts, &rep)
		runtime.ReadMemStats(&after)
		return float64(after.TotalAlloc-before.TotalAlloc) / float64(rep.VisitedStates)
	}
	short, long := perVisit(500), perVisit(4000)
	// Linear growth would make long/short about 8; a flat cost keeps it near 1.
	if long > 2*short {
		t.Fatalf("bytes per visited definition grew with the chain: %.0f at 500, %.0f at 4000", short, long)
	}
}
