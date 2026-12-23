package pipeline

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/policy"
	policycheck "github.com/sutrakam/graphlume/internal/policy/check"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// depFixture is rollupFixture plus a package cycle (core <-> api through
// core/hooks.py), a root-level module with top-level code, and two modules in
// directories of their own that depend only on each other.
func depFixture() map[string]string {
	files := rollupFixture()
	files["core/hooks.py"] = "from api.routes import wire\n\ndef on_start():\n    return wire()\n"
	files["main.py"] = "from api.routes import wire\n\nwire()\n"
	files["lone/a.py"] = "from solo.b import fb\n\ndef fa():\n    return fb()\n"
	files["solo/b.py"] = "from lone.a import fa\n\ndef fb():\n    return fa()\n"
	return files
}

// depLiveRegistry hides the dependency summaries: Evaluate reads every edge.
type depLiveRegistry struct{ r *registry.Registry }

func (l depLiveRegistry) Files(ctx context.Context, run int64) ([]model.File, error) {
	return l.r.Files(ctx, run)
}
func (l depLiveRegistry) Symbols(ctx context.Context, run int64) ([]model.Symbol, error) {
	return l.r.Symbols(ctx, run)
}
func (l depLiveRegistry) Edges(ctx context.Context, run int64) ([]model.Edge, error) {
	return l.r.Edges(ctx, run)
}
func (l depLiveRegistry) DeprecatedSymbols(ctx context.Context, id int64) ([]model.Symbol, error) {
	return l.r.DeprecatedSymbols(ctx, id)
}
func (l depLiveRegistry) EdgeRowsInto(ctx context.Context, id int64, dst []int64) ([]model.Edge, error) {
	return l.r.EdgeRowsInto(ctx, id, dst)
}
func (l depLiveRegistry) SymbolRowsByIDs(ctx context.Context, id int64, ids []int64) ([]model.Symbol, error) {
	return l.r.SymbolRowsByIDs(ctx, id, ids)
}
func (l depLiveRegistry) TopLevelEdges(ctx context.Context, run int64) ([]registry.TopLevelEdge, error) {
	return l.r.TopLevelEdges(ctx, run)
}
func (l depLiveRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	return l.r.DependencyEdgeRefs(ctx, run, kinds)
}
func (l depLiveRegistry) FilePaths(ctx context.Context, run int64) (map[int64]string, error) {
	return l.r.FilePaths(ctx, run)
}
func (l depLiveRegistry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return l.r.SymbolNames(ctx, ids)
}

// depRecordingRegistry counts the reads of every edge.
type depRecordingRegistry struct {
	*registry.Registry
	edgeReads int
}

func (r *depRecordingRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	r.edgeReads++
	return r.Registry.DependencyEdgeRefs(ctx, run, kinds)
}

type depCase struct {
	name    string
	p       policy.Policy
	changed []string
}

func depCases() []depCase {
	changed := []string{"core/hooks.py", "api/routes.py", "main.py"}
	return []depCase{
		{"acyclic_packages", policy.Policy{Acyclic: &policy.AcyclicPackages{}}, nil},
		{"acyclic_packages low", policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "low"}}, nil},
		{"max_out_degree", policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 0, MinConfidence: "low"}}, nil},
		{"forbid_edge", policy.Policy{ForbidEdge: []policy.ForbidEdge{
			{From: "core/**", To: "api/**"}, {From: "**", To: "**", MinConfidence: "low"}}}, nil},
		{"no_new_cycles package", policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelPackage}}, changed},
		{"no_new_cycles file", policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelFile}}, changed},
	}
}

// depSummaryRows is every summary row of the run, readable and sorted.
func (h *harness) depSummaryRows() []string {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT 'dir ' || src_dir || ' -> ' || dst_dir || ' ' || rank_all || '/' || rank_nontest
		  FROM dep_dir_edges WHERE index_run_id = ?1
		UNION ALL
		SELECT 'fanout ' || s.fqn || '@' || sf.path || ' ' || f.n_low || '/' || f.n_medium || '/' || f.n_high || '/' || f.n_exact
		  FROM dep_symbol_fanout f JOIN symbols s ON s.id = f.src_id JOIN files sf ON sf.id = s.file_id
		 WHERE f.index_run_id = ?1
		UNION ALL
		SELECT 'file ' || f.path || ' in ' || d.dir || ' ' || d.is_test
		  FROM dep_file_dirs d JOIN files f ON f.id = d.file_id WHERE d.index_run_id = ?1`, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func (h *harness) dirPair(from, to string) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM dep_dir_edges WHERE index_run_id = ? AND src_dir = ? AND dst_dir = ?`,
		h.runID, from, to).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// assertDepSummaries checks the summaries three ways: against the edges
// (VerifyDependencySummaries), through every rule against every edge, and
// against a full sum of the run, which it leaves in place.
func (h *harness) assertDepSummaries(when string) policycheck.Result {
	h.t.Helper()
	ctx := context.Background()
	diff, inUse, err := h.reg.VerifyDependencySummaries(ctx, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	if !inUse {
		h.t.Fatalf("%s: the summaries are not in use: a write is still recorded as pending", when)
	}
	if len(diff) > 0 {
		h.t.Fatalf("%s: the summaries disagree with the edges:\n%s", when, strings.Join(diff, "\n"))
	}
	var acyclic policycheck.Result
	for _, c := range depCases() {
		d := func(context.Context, model.Confidence) (impact.DiffReport, error) {
			return impact.DiffReport{ChangedFiles: c.changed}, nil
		}
		live, err := policycheck.Evaluate(ctx, policycheck.Env{Policy: c.p, Reg: depLiveRegistry{h.reg}, RunID: h.runID, Diff: d})
		if err != nil {
			h.t.Fatalf("%s, %s: every edge: %v", when, c.name, err)
		}
		rec := &depRecordingRegistry{Registry: h.reg}
		got, err := policycheck.Evaluate(ctx, policycheck.Env{Policy: c.p, Reg: rec, RunID: h.runID, Diff: d})
		if err != nil {
			h.t.Fatalf("%s, %s: summaries: %v", when, c.name, err)
		}
		if rec.edgeReads != 0 {
			h.t.Fatalf("%s, %s: the summaries were fresh, yet every edge was read", when, c.name)
		}
		if !reflect.DeepEqual(got, live) {
			h.t.Fatalf("%s, %s: the summaries and every edge disagree\nsummaries:  %+v\nevery edge: %+v", when, c.name, got, live)
		}
		if c.name == "acyclic_packages low" {
			acyclic = got
		}
	}
	kept := h.depSummaryRows()
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if full := h.depSummaryRows(); !reflect.DeepEqual(kept, full) {
		h.t.Fatalf("%s: the scoped update left\n%s\nand a full sum gives\n%s", when, strings.Join(kept, "\n"), strings.Join(full, "\n"))
	}
	return acyclic
}

// The summaries follow every write an index makes to a published run:
// resolve, a small change, two files deleted together that only depended on
// each other, a rename, and a change to most files.
func TestDependencySummariesFollowEveryWrite(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, depFixture())
	if err := h.reg.MarkFileRollupStale(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	h.resolveAll()
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	if h.dirPair("lone", "solo") == 0 || h.dirPair("solo", "lone") == 0 {
		t.Fatal("the fixture has no lone <-> solo dependency, so deleting it below would check nothing")
	}
	if res := h.assertDepSummaries("after resolve"); len(res.Violations) == 0 {
		t.Fatal("the fixture's package cycles are not reported, so the comparison above checked nothing")
	}

	h.write("api/routes.py", "from api.handlers import put\nfrom core.util import helper\n\ndef wire():\n    put()\n    helper()\n")
	h.write("jobs/weekly.py", "from core.model import Model\n\ndef run():\n    return Model().save()\n")
	h.syncResolving()
	h.assertDepSummaries("after a small change")

	h.remove("lone/a.py")
	h.remove("solo/b.py")
	h.syncResolving()
	if n := h.dirPair("lone", "solo") + h.dirPair("solo", "lone"); n != 0 {
		t.Fatalf("after deleting lone/a.py and solo/b.py, %d directory pairs between them remain", n)
	}
	h.assertDepSummaries("after deleting two files that only depended on each other")

	h.rename("core/hooks.py", "hooks/hooks.py")
	h.syncResolving()
	h.assertDepSummaries("after a rename")

	for i := 0; i < 20; i++ {
		h.write(fmt.Sprintf("misc/m%02d.py", i), fmt.Sprintf("from core.util import helper\n\ndef f%02d():\n    return helper()\n", i))
	}
	h.syncResolving()
	h.assertDepSummaries("after a change to most files")
}
