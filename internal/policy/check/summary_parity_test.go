package check

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sutrakam/graphlume/internal/capability/captest"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/policy"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// liveRegistry hides the dependency summaries, so Evaluate reads every edge
// (loadDepGraphJoined), as it does whenever the summaries are not fresh.
type liveRegistry struct{ r *registry.Registry }

func (l liveRegistry) DeprecatedSymbols(ctx context.Context, id int64) ([]model.Symbol, error) {
	return l.r.DeprecatedSymbols(ctx, id)
}
func (l liveRegistry) EdgeRowsInto(ctx context.Context, id int64, dst []int64) ([]model.Edge, error) {
	return l.r.EdgeRowsInto(ctx, id, dst)
}
func (l liveRegistry) SymbolRowsByIDs(ctx context.Context, id int64, ids []int64) ([]model.Symbol, error) {
	return l.r.SymbolRowsByIDs(ctx, id, ids)
}
func (l liveRegistry) Files(ctx context.Context, run int64) ([]model.File, error) {
	return l.r.Files(ctx, run)
}
func (l liveRegistry) Symbols(ctx context.Context, run int64) ([]model.Symbol, error) {
	return l.r.Symbols(ctx, run)
}
func (l liveRegistry) Edges(ctx context.Context, run int64) ([]model.Edge, error) {
	return l.r.Edges(ctx, run)
}
func (l liveRegistry) TopLevelEdges(ctx context.Context, run int64) ([]registry.TopLevelEdge, error) {
	return l.r.TopLevelEdges(ctx, run)
}
func (l liveRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	return l.r.DependencyEdgeRefs(ctx, run, kinds)
}
func (l liveRegistry) FilePaths(ctx context.Context, run int64) (map[int64]string, error) {
	return l.r.FilePaths(ctx, run)
}
func (l liveRegistry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return l.r.SymbolNames(ctx, ids)
}

var _ dependencyEdgeSource = liveRegistry{}

// recordingRegistry is the real registry, counting how the rules read it.
type recordingRegistry struct {
	*registry.Registry
	edgeReads    int // DependencyEdgeRefs: every edge was read
	summaryReads int // DependencySummaries: the summaries were opened
}

func (r *recordingRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	r.edgeReads++
	return r.Registry.DependencyEdgeRefs(ctx, run, kinds)
}

func (r *recordingRegistry) DependencySummaries(ctx context.Context, run int64) (*registry.DependencySummaries, error) {
	r.summaryReads++
	return r.Registry.DependencySummaries(ctx, run)
}

var _ dependencySummarySource = (*recordingRegistry)(nil)

// parityCase is one policy, and the files no_new_cycles is told changed.
type parityCase struct {
	name    string
	p       policy.Policy
	changed []string
}

// evalBoth evaluates c through the summaries and through every edge, and
// fails unless the two results are identical and the summaries were read.
func evalBoth(t *testing.T, reg *registry.Registry, run int64, c parityCase) Result {
	t.Helper()
	diff := func(context.Context, model.Confidence) (impact.DiffReport, error) {
		return impact.DiffReport{ChangedFiles: c.changed}, nil
	}
	live, err := Evaluate(context.Background(), Env{Policy: c.p, Reg: liveRegistry{reg}, RunID: run, Diff: diff})
	if err != nil {
		t.Fatalf("%s: every edge: %v", c.name, err)
	}
	rec := &recordingRegistry{Registry: reg}
	got, err := Evaluate(context.Background(), Env{Policy: c.p, Reg: rec, RunID: run, Diff: diff})
	if err != nil {
		t.Fatalf("%s: summaries: %v", c.name, err)
	}
	if rec.edgeReads != 0 {
		t.Fatalf("%s: the summaries were fresh, yet every edge was read", c.name)
	}
	if !reflect.DeepEqual(got, live) {
		t.Fatalf("%s: the summaries and every edge disagree\nsummaries:  %+v\nevery edge: %+v", c.name, got, live)
	}
	return got
}

// randomIndex publishes a random dependency graph through the registry's
// writer: files in nested directories, at the root and in Go test files;
// definitions and files' top-level code; every dependency kind and one that
// is not; every confidence; evidence in the source's file, in another file,
// or none. CommitRun sums its summaries. It returns the files' paths.
func randomIndex(t *testing.T, seed int64, nEdges int) (*registry.Registry, int64, []string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(seed))
	var paths []string
	for _, dir := range []string{"", "a", "a/b", "c", "d"} {
		for i := 0; i < 3; i++ {
			name := fmt.Sprintf("f%d.go", i)
			if i == 2 {
				name = "f_test.go"
			}
			if dir != "" {
				name = dir + "/" + name
			}
			paths = append(paths, name)
		}
	}
	type sym struct {
		id   int64
		file string
		top  bool
	}
	var syms []sym
	for _, p := range paths {
		fid, err := w.AddFile(ctx, &model.File{Path: p, Language: "go", ContentHash: p})
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 3; j++ {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "F" + strconv.Itoa(j),
				FQN: p + ":F" + strconv.Itoa(j), Range: model.Range{Start: model.Position{Line: 1 + 7*j}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			syms = append(syms, sym{id, p, false})
		}
		if rng.Intn(2) == 0 {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFile, Name: registry.FileCallerName(p),
				FQN: registry.FileCallerFQN(p), Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			syms = append(syms, sym{id, p, true})
		}
	}
	kinds := []model.EdgeKind{model.EdgeCalls, model.EdgeImports, model.EdgeReferences, model.EdgeExtends,
		model.EdgeImplements, model.EdgeInstantiates, model.EdgeReads}
	confs := []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
	for i := 0; i < nEdges; i++ {
		src, dst := syms[rng.Intn(len(syms))], syms[rng.Intn(len(syms))]
		if dst.top || dst.id == src.id {
			continue
		}
		conf := confs[rng.Intn(len(confs))]
		ev := model.Evidence{Source: model.SourceSourceCode}
		if conf == model.ConfidenceExact {
			ev.Source = model.SourceCompiler
		}
		switch rng.Intn(4) {
		case 0: // no evidence: the rules place it at its source
		case 1, 2:
			ev.FilePath, ev.Range.Start.Line = src.file, 1+rng.Intn(40)
		default:
			ev.FilePath, ev.Range.Start.Line = paths[rng.Intn(len(paths))], 1+rng.Intn(40)
		}
		e := model.Edge{SrcID: src.id, DstID: dst.id, Kind: kinds[rng.Intn(len(kinds))], Confidence: conf, Evidence: ev}
		if _, err := w.AddEdge(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return reg, run.ID, paths
}

// parityCases is every rule at every floor, with scopes, globs, kinds, both
// cycle levels and several sets of changed files.
func parityCases(paths []string) []parityCase {
	var cs []parityCase
	for _, floor := range []string{"", "low", "medium", "high", "exact"} {
		cs = append(cs,
			parityCase{name: "acyclic_packages " + floor, p: policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: floor}}},
			parityCase{name: "max_out_degree 0 " + floor, p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 0, MinConfidence: floor}}},
			parityCase{name: "max_out_degree 2 " + floor, p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 2, MinConfidence: floor}}},
			parityCase{name: "forbid_edge " + floor, p: policy.Policy{ForbidEdge: []policy.ForbidEdge{
				{From: "**", To: "**", MinConfidence: floor},
				{Name: "a never reaches c", From: "a/**", To: "c/**", Kinds: []string{"CALLS", "IMPORTS"}, MinConfidence: floor},
			}}},
		)
	}
	cs = append(cs,
		parityCase{name: "acyclic_packages in a", p: policy.Policy{Acyclic: &policy.AcyclicPackages{Scope: "a", MinConfidence: "low"}}},
		parityCase{name: "max_out_degree in a", p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Scope: "a", Limit: 1, MinConfidence: "low"}}},
		parityCase{name: "forbid_edge root files", p: policy.Policy{ForbidEdge: []policy.ForbidEdge{
			{From: "*.go", To: "a/b/**", Kinds: []string{"REFERENCES"}, MinConfidence: "low"}}}},
	)
	for _, level := range []string{policy.LevelPackage, policy.LevelFile} {
		cs = append(cs,
			parityCase{name: "no_new_cycles " + level + " one file", changed: []string{paths[4]},
				p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: level}}},
			parityCase{name: "no_new_cycles " + level + " two files", changed: []string{paths[0], paths[9]},
				p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: level}}},
			parityCase{name: "no_new_cycles " + level + " every file", changed: paths,
				p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: level}}},
		)
	}
	cs = append(cs, parityCase{name: "all", changed: paths[:5], p: policy.Policy{
		NoNewCycles:  &policy.NoNewCycles{},
		MaxOutDegree: &policy.MaxOutDegree{Limit: 1},
		ForbidEdge:   []policy.ForbidEdge{{From: "a/**", To: "**"}},
		Acyclic:      &policy.AcyclicPackages{},
	}})
	return cs
}

// Every rule says exactly what it says from every edge, on random graphs. The
// last graph is dense enough that forbid_edge passes its cap of 200 and
// no_new_cycles its cap of 20, so the notes are compared too.
func TestSummariesMatchTheLiveReadOnRandomGraphs(t *testing.T) {
	seen := map[string]int{}
	notes := map[string]bool{}
	for seed := int64(1); seed <= 6; seed++ {
		edges := 120
		if seed == 6 {
			edges = 1500
		}
		reg, run, paths := randomIndex(t, seed, edges)
		for _, c := range parityCases(paths) {
			res := evalBoth(t, reg, run, c)
			for _, v := range res.Violations {
				seen[v.Rule]++
			}
			for _, n := range res.Notes {
				notes[strings.SplitN(n, ":", 2)[0]] = true
			}
		}
	}
	for _, rule := range []string{policy.RuleAcyclic, policy.RuleNoNewCycles, policy.RuleMaxOutDegree, policy.RuleForbidEdge} {
		if seen[rule] == 0 {
			t.Errorf("no %s violation in any random graph: the comparison checked nothing for it", rule)
		}
	}
	for _, n := range []string{"forbid_edge #1 (** -> **)", "no_new_cycles"} {
		if !notes[n] {
			t.Errorf("no %q note in any random graph: the caps were not compared", n)
		}
	}
}

// The same on the synthetic index's shape (hubs, test files, every edge
// written in bench.go): the benchmark's own rules, and a diff naming
// bench.go, which puts every dependency in a changed file.
func TestSummariesMatchTheLiveReadOnTheSyntheticIndex(t *testing.T) {
	spec := captest.SyntheticSpec{Symbols: 6_000, LocalFan: 4, Hubs: 20, HubFan: 200, TestEvery: 20, Files: 200}
	deps, run, _ := captest.BuildSynthetic(t, spec)
	reg, ok := deps.Registry.(*registry.Registry)
	if !ok {
		t.Fatal("the synthetic fixture did not return the real registry")
	}
	forbid := []policy.ForbidEdge{
		{Name: "low packages never reach high ones", From: "pkg1*/**", To: "pkg9*/**"},
		{From: "pkg2*/**", To: "pkg3*/**", MinConfidence: "high"},
	}
	for _, c := range []parityCase{
		{name: "no_new_cycles", changed: []string{"pkg0/file0.go", "pkg5/file50.go"},
			p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelPackage}}},
		{name: "no_new_cycles through every edge", changed: []string{"bench.go"},
			p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelPackage}}},
		{name: "max_out_degree", p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 6}}},
		{name: "max_out_degree low", p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 6, MinConfidence: "low"}}},
		{name: "forbid_edge", p: policy.Policy{ForbidEdge: forbid}},
		{name: "acyclic_packages", p: policy.Policy{Acyclic: &policy.AcyclicPackages{}}},
		{name: "acyclic_packages high", p: policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "high"}}},
	} {
		evalBoth(t, reg, run, c)
	}
}

// The summaries are read only while they describe the run: not with a file
// touched since they were summed, not with the whole run marked for a sum,
// and again once an update or a full sum has caught up. Which read was used
// is one debug line.
func TestSummariesAreReadOnlyWhileTheyDescribeTheRun(t *testing.T) {
	ctx := context.Background()
	reg, run, _ := randomIndex(t, 7, 200)
	p := policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "low"}, MaxOutDegree: &policy.MaxOutDegree{Limit: 1}}
	check := func(when string, wantEdgeReads int) {
		t.Helper()
		var logs strings.Builder
		log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		rec := &recordingRegistry{Registry: reg}
		got, err := Evaluate(ctx, Env{Policy: p, Reg: rec, RunID: run, Log: log})
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if rec.summaryReads != 1 || rec.edgeReads != wantEdgeReads {
			t.Fatalf("%s: summaries opened %d times and every edge read %d times; want 1 and %d",
				when, rec.summaryReads, rec.edgeReads, wantEdgeReads)
		}
		live, err := Evaluate(ctx, Env{Policy: p, Reg: liveRegistry{reg}, RunID: run})
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if !reflect.DeepEqual(got, live) {
			t.Fatalf("%s: results differ\ngot:  %+v\nlive: %+v", when, got, live)
		}
		want := "read the dependency summaries"
		if wantEdgeReads == 1 {
			want = "read every edge"
		}
		if strings.Count(logs.String(), "policy:") != 1 || !strings.Contains(logs.String(), want) {
			t.Errorf("%s: debug log %q; want one line saying the rules %s", when, logs.String(), want)
		}
	}
	check("after the run was published", 0)

	syms, err := reg.Symbols(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddResolvedEdges(ctx, run, []model.Edge{{SrcID: syms[0].ID, DstID: syms[len(syms)-1].ID,
		Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
		Evidence: model.Evidence{FilePath: "zz.go", Range: model.Range{Start: model.Position{Line: 999}}, Source: model.SourceSourceCode}}}); err != nil {
		t.Fatal(err)
	}
	check("with a file touched since the sum", 1)
	if _, err := reg.UpdateFileRollup(ctx, run); err != nil {
		t.Fatal(err)
	}
	check("after the update", 0)
	if err := reg.MarkFileRollupStale(ctx, run); err != nil {
		t.Fatal(err)
	}
	check("with the whole run marked for a sum", 1)
	if err := reg.RefreshFileRollup(ctx, run); err != nil {
		t.Fatal(err)
	}
	check("after the full sum", 0)
}

// A run being written has no summaries yet (CommitRun sums them), and its
// writes record nothing in file_rollup_dirty, so it is read whole.
func TestAnUnpublishedRunIsReadWhole(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, p := range []string{"a/x.go", "b/y.go"} {
		fid, err := w.AddFile(ctx, &model.File{Path: p, Language: "go", ContentHash: p})
		if err != nil {
			t.Fatal(err)
		}
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "F", FQN: p + ":F",
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, e := range []model.Edge{
		{SrcID: ids[0], DstID: ids[1], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: model.Evidence{Source: model.SourceSourceCode}},
		{SrcID: ids[1], DstID: ids[0], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: model.Evidence{Source: model.SourceSourceCode}},
	} {
		if _, err := w.AddEdge(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rec := &recordingRegistry{Registry: reg}
	res, err := Evaluate(ctx, Env{Policy: policy.Policy{Acyclic: &policy.AcyclicPackages{}}, Reg: rec, RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if rec.edgeReads != 1 || len(res.Violations) != 1 {
		t.Fatalf("an unpublished run: every edge read %d times, %d violations; want 1 and the a <-> b cycle", rec.edgeReads, len(res.Violations))
	}
}

// migrationsThrough is the build's migrations up to version last, so a test
// can write an index as that older build did.
func migrationsThrough(t *testing.T, last int) fs.FS {
	t.Helper()
	shipped := store.EmbeddedMigrations()
	entries, err := fs.ReadDir(shipped, ".")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		v, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil {
			t.Fatal(err)
		}
		if v > last {
			continue
		}
		body, err := fs.ReadFile(shipped, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = &fstest.MapFile{Data: body}
	}
	return out
}

// An index written by a v5 build has no summaries. Upgraded, its run is
// marked for a full sum, so the rules read every edge until the next index
// or resolve sums them, and say the same before and after.
func TestAnUpgradedIndexReadsEveryEdgeUntilItIsSummed(t *testing.T) {
	ctx := context.Background()
	restore := store.WithMigrationsForTesting(migrationsThrough(t, 5))
	t.Cleanup(restore)
	db, err := store.Open(ctx, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	// Written while uncommitted, as an index is, so the rollup triggers
	// recorded nothing; then published.
	for _, s := range []string{
		`INSERT INTO index_runs (id, status, started_unix) VALUES (1, 'indexing', 0)`,
		`INSERT INTO files (id, index_run_id, path, content_hash) VALUES (1, 1, 'a/x.go', 'a'), (2, 1, 'b/y.go', 'b')`,
		`INSERT INTO symbols (id, index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
		 VALUES (1, 1, 1, 'function', 'X', 'a.X', 3, 'high', 'source_code'), (2, 1, 2, 'function', 'Y', 'b.Y', 5, 'high', 'source_code')`,
		`INSERT INTO edges (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
		 VALUES (1, 1, 2, 'CALLS', 'high', 'a/x.go', 4, 'source_code'), (1, 2, 1, 'CALLS', 'high', 'b/y.go', 6, 'source_code')`,
		`UPDATE index_runs SET status = 'ready', committed = 1 WHERE id = 1`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed a v5 index: %v", err)
		}
	}
	restore()
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatalf("upgrade to v6: %v", err)
	}
	var marked int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM file_rollup_dirty WHERE index_run_id = 1 AND file_id = 0`).Scan(&marked); err != nil {
		t.Fatal(err)
	}
	if marked != 1 {
		t.Fatalf("the upgrade marked the published run %d times for a full sum; want 1", marked)
	}

	reg := registry.New(db)
	p := policy.Policy{Acyclic: &policy.AcyclicPackages{}}
	rec := &recordingRegistry{Registry: reg}
	before, err := Evaluate(ctx, Env{Policy: p, Reg: rec, RunID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rec.edgeReads != 1 || len(before.Violations) != 1 {
		t.Fatalf("upgraded: every edge read %d times, %d violations; want 1 and the a <-> b cycle", rec.edgeReads, len(before.Violations))
	}
	if err := reg.RefreshFileRollup(ctx, 1); err != nil {
		t.Fatal(err)
	}
	rec = &recordingRegistry{Registry: reg}
	after, err := Evaluate(ctx, Env{Policy: p, Reg: rec, RunID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rec.edgeReads != 0 || !reflect.DeepEqual(after, before) {
		t.Fatalf("summed: every edge read %d times; result\n%+v\nwant 0 and\n%+v", rec.edgeReads, after, before)
	}
}

// no_new_cycles reads its graph from summaries of policy.DependencyKinds,
// which is right only while its own kinds are that same set.
func TestCycleKindsAreTheDependencyKinds(t *testing.T) {
	if len(cycleKinds) != len(policy.DependencyKinds) {
		t.Fatalf("cycleKinds has %d kinds, policy.DependencyKinds %d", len(cycleKinds), len(policy.DependencyKinds))
	}
	for _, k := range policy.DependencyKinds {
		if !cycleKinds[model.EdgeKind(k)] {
			t.Errorf("%s is a dependency kind but not a cycle kind", k)
		}
	}
}
