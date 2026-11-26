package check

import (
	"context"
	"math/rand"
	"reflect"
	"sort"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// layered is a small index: api -> service -> store, and an api handler
// that calls the store directly at internal/api/user.go:17 (high) and
// imports it at internal/api/user.go:3 (exact), plus a low name match.
func layered() fakeFanoutReg {
	call := func(src, dst int64, kind model.EdgeKind, conf model.Confidence, file string, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: kind, Confidence: conf,
			Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: line}}}}
	}
	return fakeFanoutReg{
		files: []model.File{
			{ID: 1, Path: "internal/api/user.go"},
			{ID: 2, Path: "internal/service/user.go"},
			{ID: 3, Path: "internal/store/user.go"},
			{ID: 4, Path: "internal/apikeys/keys.go"},
		},
		symbols: []model.Symbol{
			{ID: 10, FileID: 1, Name: "GetUser", Range: model.Range{Start: model.Position{Line: 10}}},
			{ID: 20, FileID: 2, Name: "Users", Range: model.Range{Start: model.Position{Line: 5}}},
			{ID: 30, FileID: 3, Name: "LoadUser", Range: model.Range{Start: model.Position{Line: 8}}},
			{ID: 40, FileID: 4, Name: "Rotate", Range: model.Range{Start: model.Position{Line: 2}}},
		},
		edges: []model.Edge{
			call(10, 20, model.EdgeCalls, model.ConfidenceExact, "internal/api/user.go", 12),
			call(20, 30, model.EdgeCalls, model.ConfidenceExact, "internal/service/user.go", 7),
			call(10, 30, model.EdgeCalls, model.ConfidenceHigh, "internal/api/user.go", 17),
			call(10, 30, model.EdgeImports, model.ConfidenceExact, "internal/api/user.go", 3),
			call(40, 30, model.EdgeCalls, model.ConfidenceLow, "internal/apikeys/keys.go", 4),
			call(10, 30, model.EdgeTestedBy, model.ConfidenceExact, "internal/api/user.go", 30),
		},
	}
}

func evaluate(t *testing.T, reg fakeFanoutReg, p policy.Policy) Result {
	t.Helper()
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	res, err := Evaluate(context.Background(), Env{Policy: p, Reg: reg, RunID: 1})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	return res
}

// Each forbidden dependency is a violation at the exact file and line that
// writes it, in the order written; the floor and the kinds filter apply.
func TestForbidEdgeReportsExactFileAndLine(t *testing.T) {
	res := evaluate(t, layered(), policy.Policy{ForbidEdge: []policy.ForbidEdge{
		{Name: "handlers do not touch the store", From: "internal/api/**", To: "internal/store/**"},
	}})
	type loc struct {
		path string
		line int
		conf string
	}
	var got []loc
	for _, v := range res.Violations {
		if v.RuleID != "graphlume.policy.forbid-edge" || v.Severity != policy.SeverityError {
			t.Fatalf("violation: %+v", v)
		}
		got = append(got, loc{v.Path, v.Line, v.Confidence})
	}
	want := []loc{{"internal/api/user.go", 3, "exact"}, {"internal/api/user.go", 17, "high"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if m := res.Violations[1].Message; m != "forbid_edge handlers do not touch the store: GetUser (internal/api/user.go) CALLS LoadUser (internal/store/user.go)" {
		t.Fatalf("message: %s", m)
	}

	// min_confidence exact keeps only the import; kinds [CALLS] only the call.
	if res := evaluate(t, layered(), policy.Policy{ForbidEdge: []policy.ForbidEdge{
		{From: "internal/api/**", To: "internal/store/**", MinConfidence: "exact"},
	}}); len(res.Violations) != 1 || res.Violations[0].Line != 3 {
		t.Fatalf("min_confidence exact: %+v", res.Violations)
	}
	if res := evaluate(t, layered(), policy.Policy{ForbidEdge: []policy.ForbidEdge{
		{From: "internal/api/**", To: "internal/store/**", Kinds: []string{"CALLS"}},
	}}); len(res.Violations) != 1 || res.Violations[0].Line != 17 {
		t.Fatalf("kinds CALLS: %+v", res.Violations)
	}
	// internal/api/** never covers internal/apikeys, and the low edge from
	// there is below the default floor anyway.
	if res := evaluate(t, layered(), policy.Policy{ForbidEdge: []policy.ForbidEdge{
		{From: "internal/apikeys/**", To: "internal/store/**", MinConfidence: "low", Severity: policy.SeverityWarning},
	}}); len(res.Violations) != 1 || res.Violations[0].Path != "internal/apikeys/keys.go" || res.Violations[0].Line != 4 {
		t.Fatalf("apikeys: %+v", res.Violations)
	}
}

func TestForbidEdgeValidation(t *testing.T) {
	for name, fe := range map[string]policy.ForbidEdge{
		"empty from":   {To: "a/**"},
		"bad glob":     {From: "a/[", To: "b/**"},
		"unknown kind": {From: "a/**", To: "b/**", Kinds: []string{"CONTAINS"}},
		"bad floor":    {From: "a/**", To: "b/**", MinConfidence: "certain"},
	} {
		if err := (policy.Policy{ForbidEdge: []policy.ForbidEdge{fe}}).Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// cyclic has two package cycles: a <-> b, and c -> d -> e -> c with a
// shortcut d -> c, plus a self-contained package f.
func cyclic() fakeFanoutReg {
	files := []model.File{}
	symbols := []model.Symbol{}
	for i, p := range []string{"a", "b", "c", "d", "e", "f"} {
		id := int64(i + 1)
		files = append(files, model.File{ID: id, Path: "pkg/" + p + "/x.go"})
		symbols = append(symbols, model.Symbol{ID: id * 10, FileID: id, Name: "F" + p, Range: model.Range{Start: model.Position{Line: 1}}})
	}
	e := func(src, dst int64, line int, conf model.Confidence) model.Edge {
		return model.Edge{SrcID: src * 10, DstID: dst * 10, Kind: model.EdgeCalls, Confidence: conf,
			Evidence: model.Evidence{FilePath: files[src-1].Path, Range: model.Range{Start: model.Position{Line: line}}}}
	}
	return fakeFanoutReg{files: files, symbols: symbols, edges: []model.Edge{
		e(1, 2, 5, model.ConfidenceExact), e(2, 1, 6, model.ConfidenceHigh),
		e(3, 4, 7, model.ConfidenceExact), e(4, 5, 8, model.ConfidenceExact), e(5, 3, 9, model.ConfidenceMedium),
		e(4, 3, 10, model.ConfidenceHigh),
		e(6, 1, 11, model.ConfidenceExact),
		// Below the default floor: does not close a cycle f <- a.
		e(1, 6, 12, model.ConfidenceLow),
	}}
}

// Tarjan finds every cycle, one violation each, with a shortest path through
// the smallest package, its first hop's file:line, and the weakest edge as
// its confidence; the same however the edges are ordered.
func TestAcyclicPackagesIsDeterministic(t *testing.T) {
	base := cyclic()
	want := evaluate(t, base, policy.Policy{Acyclic: &policy.AcyclicPackages{}}).Violations
	if len(want) != 2 {
		t.Fatalf("want 2 cycles, got %+v", want)
	}
	if want[0].Message != "package cycle: pkg/a -> pkg/b -> pkg/a" || want[0].Path != "pkg/a/x.go" || want[0].Line != 5 || want[0].Confidence != "high" {
		t.Fatalf("first cycle: %+v", want[0])
	}
	if want[1].Message != "package cycle: pkg/c -> pkg/d -> pkg/c; 3 packages in all are in this cycle's strongly connected component" ||
		want[1].Path != "pkg/c/x.go" || want[1].Line != 7 || want[1].RuleID != "graphlume.policy.acyclic-packages" {
		t.Fatalf("second cycle: %+v", want[1])
	}
	r := rand.New(rand.NewSource(3))
	for i := 0; i < 50; i++ {
		reg := cyclic()
		r.Shuffle(len(reg.edges), func(a, b int) { reg.edges[a], reg.edges[b] = reg.edges[b], reg.edges[a] })
		r.Shuffle(len(reg.files), func(a, b int) { reg.files[a], reg.files[b] = reg.files[b], reg.files[a] })
		got := evaluate(t, reg, policy.Policy{Acyclic: &policy.AcyclicPackages{}}).Violations
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("run %d: cycles changed with input order:\n%+v\nwant\n%+v", i, got, want)
		}
	}

	// min_confidence low admits the a -> f edge, which closes a <-> f.
	low := evaluate(t, base, policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "low"}}).Violations
	if len(low) != 2 || low[0].Message != "package cycle: pkg/a -> pkg/b -> pkg/a; 3 packages in all are in this cycle's strongly connected component" {
		t.Fatalf("with low edges: %+v", low)
	}
	// A scope of one package leaves no cycle; a glob over all of them keeps both.
	if got := evaluate(t, base, policy.Policy{Acyclic: &policy.AcyclicPackages{Scope: "pkg/c"}}).Violations; len(got) != 0 {
		t.Fatalf("scope pkg/c: %+v", got)
	}
	if got := evaluate(t, base, policy.Policy{Acyclic: &policy.AcyclicPackages{Scope: "pkg/*"}}).Violations; !reflect.DeepEqual(got, want) {
		t.Fatalf("scope pkg/*: %+v", got)
	}
	if err := (policy.Policy{Acyclic: &policy.AcyclicPackages{Scope: "pkg/[cde]"}}).Validate(); err == nil {
		t.Fatal("a [ ] class, which the dialect does not have, was accepted")
	}
}

func TestTarjanOnALongChain(t *testing.T) {
	// A 20,000-package chain closed into one loop: an iterative walk, so no
	// stack depth problem, and one component.
	const n = 20000
	nodes := make([]string, n)
	adj := map[string][]string{}
	for i := 0; i < n; i++ {
		nodes[i] = string(rune('a'+i%26)) + "/" + itoa(i)
	}
	for i := 0; i < n; i++ {
		adj[nodes[i]] = []string{nodes[(i+1)%n]}
	}
	sort.Strings(nodes)
	comps, err := tarjan(context.Background(), nodes, adj)
	if err != nil || len(comps) != 1 || len(comps[0]) != n {
		t.Fatalf("got %d components (%v)", len(comps), err)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

// A cycle closed only by a Go test file's import is not a package cycle: go
// builds a package's tests as their own unit, so it compiles.
func TestAcyclicPackagesIgnoresGoTestImports(t *testing.T) {
	edge := func(src, dst int64, file string) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeImports, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: 3}}}}
	}
	reg := fakeFanoutReg{
		files: []model.File{
			{ID: 1, Path: "internal/fs/walk.go"},
			{ID: 2, Path: "internal/fs/hidden_test.go"},
			{ID: 3, Path: "internal/config/config.go"},
		},
		symbols: []model.Symbol{
			{ID: 10, FileID: 1, Name: "Walk"},
			{ID: 11, FileID: 2, Name: "TestHidden"},
			{ID: 30, FileID: 3, Name: "Load"},
		},
		edges: []model.Edge{
			edge(30, 10, "internal/config/config.go"),  // config -> fs
			edge(11, 30, "internal/fs/hidden_test.go"), // fs's test -> config
		},
	}
	if got := evaluate(t, reg, policy.Policy{Acyclic: &policy.AcyclicPackages{}}).Violations; len(got) != 0 {
		t.Fatalf("a test-only import made a package cycle: %+v", got)
	}
	// The same import from production code is a cycle.
	reg.files[1].Path = "internal/fs/hidden.go"
	reg.edges[1].Evidence.FilePath = "internal/fs/hidden.go"
	if got := evaluate(t, reg, policy.Policy{Acyclic: &policy.AcyclicPackages{}}).Violations; len(got) != 1 {
		t.Fatalf("a production import cycle was missed: %+v", got)
	}
}
