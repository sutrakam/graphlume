package registry

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestFrontierReadsMatchTheWholeRunReads: each frontier read returns exactly
// what filtering the whole-run read would, in the same order, and nothing of
// another run.
func TestFrontierReadsMatchTheWholeRunReads(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, []fileSpec{
		{path: "api/routes.go", lang: "go", hash: "h1", syms: []symSpec{
			{fqn: "api/routes.go#GET /a", name: "GET /a", line: 1, kind: model.KindEndpoint},
			{fqn: "api/routes.go#GET /b", name: "GET /b", line: 2, kind: model.KindEndpoint},
		}},
		{path: "api/h.go", lang: "go", hash: "h2", syms: []symSpec{
			{fqn: "api/h.go:A", name: "A", line: 5, kind: model.KindFunction},
			{fqn: "api/h.go:B", name: "B", line: 20, kind: model.KindFunction},
			{fqn: "api/h.go:S.ServeHTTP", name: "ServeHTTP", line: 40, kind: model.KindMethod},
		}},
		{path: "db/q.go", lang: "go", hash: "h3", syms: []symSpec{
			{fqn: "db/q.go:Q", name: "Q", line: 3, kind: model.KindFunction},
		}},
	}, []edgeSpec{
		{srcFQN: "api/routes.go#GET /a", dstFQN: "api/h.go:A", kind: model.EdgeExposes, conf: model.ConfidenceHigh, source: model.SourceSourceCode, evFile: "api/routes.go", evLine: 1},
		{srcFQN: "api/routes.go#GET /b", dstFQN: "api/h.go:A", kind: model.EdgeExposes, conf: model.ConfidenceHigh, source: model.SourceSourceCode, evFile: "api/routes.go", evLine: 2},
		{srcFQN: "api/h.go:A", dstFQN: "db/q.go:Q", kind: model.EdgeCalls, conf: model.ConfidenceExact, source: model.SourceCompiler, evFile: "api/h.go", evLine: 7},
		{srcFQN: "api/h.go:A", dstFQN: "api/h.go:B", kind: model.EdgeCalls, conf: model.ConfidenceHigh, source: model.SourceSourceCode, evFile: "api/h.go", evLine: 8},
		{srcFQN: "api/h.go:B", dstFQN: "db/q.go:Q", kind: model.EdgeCalls, conf: model.ConfidenceMedium, source: model.SourceSourceCode, evFile: "api/h.go", evLine: 21},
		{srcFQN: "api/h.go:B", dstFQN: "db/q.go:Q", kind: model.EdgeReferences, conf: model.ConfidenceHigh, source: model.SourceSourceCode, evFile: "api/h.go", evLine: 22},
	})
	// A second run with the same shape must never leak into the first.
	other, err := r.BeginRun(ctx, "auto", "rev2")
	if err != nil {
		t.Fatal(err)
	}
	writeContent(t, r, other.ID, []fileSpec{{path: "api/h.go", lang: "go", hash: "o", syms: []symSpec{
		{fqn: "api/h.go:A", name: "A", line: 5, kind: model.KindFunction},
		{fqn: "api/h.go:S.ServeHTTP", name: "ServeHTTP", line: 40, kind: model.KindMethod},
	}}}, nil)

	allEdges, err := r.Edges(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	filter := func(keep func(model.Edge) bool) []model.Edge {
		var out []model.Edge
		for _, e := range allEdges {
			if keep(e) {
				out = append(out, e)
			}
		}
		return out
	}
	a, b, q := ids["api/h.go:A"], ids["api/h.go:B"], ids["db/q.go:Q"]

	from, err := r.EdgesFrom(ctx, run.ID, []int64{b, a}, model.EdgeCalls)
	if err != nil {
		t.Fatal(err)
	}
	if want := filter(func(e model.Edge) bool {
		return (e.SrcID == a || e.SrcID == b) && e.Kind == model.EdgeCalls
	}); len(from) != 3 || !reflect.DeepEqual(from, want) {
		t.Fatalf("EdgesFrom:\n got %+v\nwant %+v", from, want)
	}
	into, err := r.EdgesInto(ctx, run.ID, []int64{q, a}, model.EdgeCalls, model.EdgeExposes)
	if err != nil {
		t.Fatal(err)
	}
	if want := filter(func(e model.Edge) bool {
		return (e.DstID == q || e.DstID == a) && (e.Kind == model.EdgeCalls || e.Kind == model.EdgeExposes)
	}); len(into) != 4 || !reflect.DeepEqual(into, want) {
		t.Fatalf("EdgesInto:\n got %+v\nwant %+v", into, want)
	}
	if none, err := r.EdgesFrom(ctx, run.ID, nil, model.EdgeCalls); err != nil || none != nil {
		t.Fatalf("EdgesFrom of no ids = %v, %v", none, err)
	}

	targets, err := r.EdgeTargets(ctx, run.ID, model.EdgeExposes)
	if err != nil || !reflect.DeepEqual(targets, []int64{a}) {
		t.Fatalf("EdgeTargets = %v, %v; want [%d]", targets, err, a)
	}

	allSyms, err := r.Symbols(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]model.Symbol{}
	for _, s := range allSyms {
		byID[s.ID] = s
	}
	placed, err := r.PlacedSymbols(ctx, run.ID, []int64{q, a, 999999})
	if err != nil {
		t.Fatal(err)
	}
	if len(placed) != 2 || placed[0].ID != a || placed[1].ID != q {
		t.Fatalf("PlacedSymbols = %+v, want A then Q", placed)
	}
	for _, p := range placed {
		if !reflect.DeepEqual(p.Symbol, byID[p.ID]) {
			t.Errorf("PlacedSymbols %d:\n got %+v\nwant %+v", p.ID, p.Symbol, byID[p.ID])
		}
	}
	if placed[0].Path != "api/h.go" || placed[1].Path != "db/q.go" {
		t.Errorf("paths %q, %q", placed[0].Path, placed[1].Path)
	}
	named, err := r.PlacedSymbolsNamed(ctx, run.ID, "ServeHTTP")
	if err != nil || len(named) != 1 || named[0].ID != ids["api/h.go:S.ServeHTTP"] || named[0].Path != "api/h.go" {
		t.Fatalf("PlacedSymbolsNamed = %+v, %v; want this run's ServeHTTP only", named, err)
	}
}

func TestReferencesNamedInReadsOnlyTheFilesAsked(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	runID := seedImportsAndRefs(t, r, 0)

	all, err := r.ReferencesNamed(ctx, runID, []string{"ExactArgs", "require"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.ReferencesNamedIn(ctx, runID, []string{"ExactArgs", "require"}, []string{"web/app.js", "gone.go"})
	if err != nil {
		t.Fatal(err)
	}
	var want []ReferenceSite
	for _, s := range all {
		if s.File == "web/app.js" {
			want = append(want, s)
		}
	}
	if len(want) != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("ReferencesNamedIn = %+v, want %+v", got, want)
	}
	if none, err := r.ReferencesNamedIn(ctx, runID, []string{"require"}, nil); err != nil || none != nil {
		t.Fatalf("ReferencesNamedIn with no files = %v, %v", none, err)
	}
}

// TestFrontierReadsProbeByIndex: a frontier is a handful of ids out of a
// run of hundreds of thousands of edges and symbols, so each read must probe
// an index by id and never scan the run.
func TestFrontierReadsProbeByIndex(t *testing.T) {
	_, db := newTestRegistry(t)
	for name, tc := range map[string]struct {
		query string
		args  []any
		want  string
	}{
		"EdgesFrom":         {edgesFromSQL, []any{int64(1), "[1,2]", `["CALLS"]`}, "idx_edges_src"},
		"EdgesInto":         {edgesIntoSQL, []any{int64(1), "[1,2]", `["CALLS"]`}, "idx_edges_dst"},
		"PlacedSymbols":     {placedSymbolsByIDSQL, []any{int64(1), "[1,2]"}, "INTEGER PRIMARY KEY"},
		"ReferencesNamedIn": {referencesNamedInSQL, []any{int64(1), `["a.go"]`, `["exec"]`}, "idx_refs_file_line"},
	} {
		plan := strings.Join(queryPlan(t, db, tc.query, tc.args...), "\n")
		if !strings.Contains(plan, tc.want) || strings.Contains(plan, "SCAN e\n") || strings.Contains(plan, "SCAN s\n") {
			t.Errorf("%s does not probe %s:\n%s", name, tc.want, plan)
		}
	}
}
