package taint

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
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
// definitions, sanitizers, sink call sites and dynamic call sites.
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
