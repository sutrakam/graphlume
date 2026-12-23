package check

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/architecture"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/engine"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/policy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// The invariant these tests hold: a policy never fails on a `low` edge. A
// violation resting on one is reported, as a warning, whatever
// engine.edge_correctness says and whatever min_confidence asks for.

func TestArchitectureLowEdgeNeverErrorsWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	vs := archViolations(policy.ArchRule{Severity: policy.SeverityError}, archReport())
	if len(vs) != 3 {
		t.Fatalf("%d violations, want 3: a low edge is still reported", len(vs))
	}
	// exact and medium keep the rule's severity with the switch off; low never
	// carries error.
	want := []policy.Severity{policy.SeverityError, policy.SeverityError, policy.SeverityWarning}
	for i, v := range vs {
		if v.Severity != want[i] {
			t.Errorf("%s (%s): severity %s, want %s", v.Path, v.Confidence, v.Severity, want[i])
		}
	}
	if !strings.Contains(vs[2].Message, "does not fail") {
		t.Errorf("message does not say why it does not fail: %q", vs[2].Message)
	}
}

func TestArchitectureLowEdgeNeverErrorsAtMinConfidenceLow(t *testing.T) {
	for _, on := range []bool{true, false} {
		func() {
			defer engine.SwapEdgeCorrectness(on)()
			vs := archViolations(policy.ArchRule{Severity: policy.SeverityError, MinConfidence: "low"}, archReport())
			if vs[0].Severity != policy.SeverityError {
				t.Errorf("switch %v: exact edge %s, want error", on, vs[0].Severity)
			}
			if vs[2].Severity != policy.SeverityWarning {
				t.Errorf("switch %v: low edge %s, want warning even at min_confidence low", on, vs[2].Severity)
			}
		}()
	}
}

func dataReport(confs ...string) architecture.Report {
	var rep architecture.Report
	for i, c := range confs {
		rep.DataViolations = append(rep.DataViolations, architecture.DataViolation{
			RuleID: "pci", Severity: "high", Verdict: "forbidden",
			Path: architecture.DataPath{Endpoint: "GET /x", Table: "cards", Confidence: c,
				Steps: []architecture.PathStep{{Symbol: "h", FilePath: "a.go", Line: i + 1}}},
		})
	}
	return rep
}

func TestArchitectureDataViolationRespectsTheConfidenceFloor(t *testing.T) {
	rep := dataReport("exact", "high", "medium", "low")
	cases := []struct {
		on   bool
		want []policy.Severity
	}{
		// Switch on: the default floor for an error rule is high.
		{true, []policy.Severity{policy.SeverityError, policy.SeverityError, policy.SeverityWarning, policy.SeverityWarning}},
		// Switch off: the floor is medium, so only low stands down.
		{false, []policy.Severity{policy.SeverityError, policy.SeverityError, policy.SeverityError, policy.SeverityWarning}},
	}
	for _, c := range cases {
		func() {
			defer engine.SwapEdgeCorrectness(c.on)()
			vs := archViolations(policy.ArchRule{Severity: policy.SeverityError}, rep)
			if len(vs) != 4 {
				t.Fatalf("switch %v: %d violations, want 4", c.on, len(vs))
			}
			for i, v := range vs {
				if v.Severity != c.want[i] {
					t.Errorf("switch %v: data path at %s confidence: severity %s, want %s", c.on, rep.DataViolations[i].Path.Confidence, v.Severity, c.want[i])
				}
				if v.Confidence != rep.DataViolations[i].Path.Confidence {
					t.Errorf("switch %v: violation confidence %q, want the path's %q", c.on, v.Confidence, rep.DataViolations[i].Path.Confidence)
				}
			}
		}()
	}
}

func contractEnv(t *testing.T, findings ...multirepo.ContractFinding) Env {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "estate.yml"), []byte("members: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return Env{
		Root:   root,
		Policy: policy.Policy{Contracts: &policy.Contracts{Estate: "estate.yml"}},
		Contracts: func(context.Context, string) (*multirepo.ContractReport, error) {
			return &multirepo.ContractReport{Findings: findings}, nil
		},
	}
}

func TestContractFindingBelowMediumNeverFails(t *testing.T) {
	for _, on := range []bool{true, false} {
		func() {
			defer engine.SwapEdgeCorrectness(on)()
			res, err := Evaluate(context.Background(), contractEnv(t, multirepo.ContractFinding{
				Kind: multirepo.ContractPathVariables, Confidence: model.ConfidenceLow}))
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Violations) != 1 {
				t.Fatalf("switch %v: %d violations, want the low finding reported", on, len(res.Violations))
			}
			if v := res.Violations[0]; v.Severity != policy.SeverityWarning || v.Confidence != "low" {
				t.Errorf("switch %v: low contract finding is %s at %q, want warning at low", on, v.Severity, v.Confidence)
			}
			if res.Failed() {
				t.Errorf("switch %v: a low-confidence contract finding fails the policy check", on)
			}
		}()
	}
}

func TestContractFindingAtMediumOrBetterKeepsTheRuleSeverity(t *testing.T) {
	for _, conf := range []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium} {
		res, err := Evaluate(context.Background(), contractEnv(t, multirepo.ContractFinding{
			Kind: multirepo.ContractMethodMismatch, Confidence: conf}))
		if err != nil {
			t.Fatal(err)
		}
		if !res.Failed() || res.Violations[0].Severity != policy.SeverityError {
			t.Errorf("%s contract finding: severity %s, want error", conf, res.Violations[0].Severity)
		}
	}
}

// twoPackages is api/h.go Handle -> store/s.go Save (and Other), with the
// edges given as (src, dst, confidence).
func twoPackages(edges ...[3]any) fakeFanoutReg {
	reg := fakeFanoutReg{
		files: []model.File{{ID: 1, Path: "api/h.go"}, {ID: 2, Path: "store/s.go"}},
		symbols: []model.Symbol{
			{ID: 10, FileID: 1, Name: "Handle", Range: model.Range{Start: model.Position{Line: 5}}},
			{ID: 20, FileID: 2, Name: "Save", Range: model.Range{Start: model.Position{Line: 3}}},
			{ID: 21, FileID: 2, Name: "Other", Range: model.Range{Start: model.Position{Line: 9}}},
		},
	}
	path := map[int64]string{10: "api/h.go", 20: "store/s.go", 21: "store/s.go"}
	for i, e := range edges {
		src, dst := int64(e[0].(int)), int64(e[1].(int))
		reg.edges = append(reg.edges, model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls,
			Confidence: e[2].(model.Confidence),
			Evidence:   model.Evidence{FilePath: path[src], Range: model.Range{Start: model.Position{Line: 6 + i}}}})
	}
	return reg
}

// forbid_edge with min_confidence: low reports the dependency a low edge
// records and does not fail the check on it. It failed the build with an
// ERROR while the SARIF for the same finding was a note.
func TestForbidEdgeAtMinConfidenceLowNeverFailsOnALowEdge(t *testing.T) {
	p := policy.Policy{ForbidEdge: []policy.ForbidEdge{{From: "api/**", To: "store/**", MinConfidence: "low"}}}
	for _, on := range []bool{true, false} {
		func() {
			defer engine.SwapEdgeCorrectness(on)()
			res := evaluate(t, twoPackages([3]any{10, 20, model.ConfidenceLow}), p)
			if len(res.Violations) != 1 {
				t.Fatalf("switch %v: %d violations, want the low edge reported", on, len(res.Violations))
			}
			v := res.Violations[0]
			if v.Severity != policy.SeverityWarning || v.Confidence != "low" || !strings.Contains(v.Message, "does not fail") {
				t.Errorf("switch %v: %s at %q: %q, want a warning at low that says it does not fail", on, v.Severity, v.Confidence, v.Message)
			}
			if res.Failed() {
				t.Errorf("switch %v: a low edge fails the policy check", on)
			}
		}()
	}
	// The same dependency on a medium edge still fails: the floor stands a
	// guess down, nothing more.
	res := evaluate(t, twoPackages([3]any{10, 20, model.ConfidenceMedium}), p)
	if !res.Failed() || len(res.Violations) != 1 || res.Violations[0].Severity != policy.SeverityError {
		t.Fatalf("a medium edge must fail forbid_edge: %+v", res.Violations)
	}
}

// A package cycle closed only by a low edge is reported and does not fail.
func TestPackageCycleThroughALowEdgeNeverFails(t *testing.T) {
	p := policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "low"}}
	res := evaluate(t, twoPackages([3]any{10, 20, model.ConfidenceHigh}, [3]any{20, 10, model.ConfidenceLow}), p)
	if len(res.Violations) != 1 || res.Violations[0].Severity != policy.SeverityWarning || res.Failed() {
		t.Fatalf("a cycle through a low edge: %+v, want one warning", res.Violations)
	}
	res = evaluate(t, twoPackages([3]any{10, 20, model.ConfidenceHigh}, [3]any{20, 10, model.ConfidenceMedium}), p)
	if !res.Failed() {
		t.Fatalf("a cycle on medium edges must fail: %+v", res.Violations)
	}
}

// max_out_degree over its limit only when low edges are counted is reported
// and does not fail; over it on medium edges alone, it fails.
func TestOutDegreeOverTheLimitOnlyByLowEdgesNeverFails(t *testing.T) {
	p := policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 1, MinConfidence: "low"}}
	res := evaluate(t, twoPackages([3]any{10, 20, model.ConfidenceHigh}, [3]any{10, 21, model.ConfidenceLow}), p)
	if len(res.Violations) != 1 || res.Violations[0].Severity != policy.SeverityWarning || res.Failed() ||
		!strings.Contains(res.Violations[0].Message, "only when low-confidence edges are counted") {
		t.Fatalf("fan-out over the limit by a low edge: %+v, want one warning that says why", res.Violations)
	}
	res = evaluate(t, twoPackages([3]any{10, 20, model.ConfidenceHigh}, [3]any{10, 21, model.ConfidenceMedium}), p)
	if !res.Failed() {
		t.Fatalf("fan-out over the limit on medium edges must fail: %+v", res.Violations)
	}
}

// max_blast_radius over its bound only when low dependants are counted is
// reported and does not fail.
func TestBlastRadiusOverTheBoundOnlyByLowDependantsNeverFails(t *testing.T) {
	one := 1
	r := policy.MaxBlastRadius{Symbols: &one, MinConfidence: "low"}
	d := impact.DiffReport{Impacted: []impact.Impacted{
		impacted(1, "a.go", model.ConfidenceHigh), impacted(2, "b.go", model.ConfidenceLow),
	}}
	env := Env{Policy: policy.Policy{MaxBlastRadius: &r},
		Diff: func(context.Context, model.Confidence) (impact.DiffReport, error) { return d, nil }}
	res, err := Evaluate(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Violations) != 1 || res.Violations[0].Severity != policy.SeverityWarning || res.Failed() {
		t.Fatalf("blast radius over the bound by a low dependant: %+v, want one warning", res.Violations)
	}
	d.Impacted[1] = impacted(2, "b.go", model.ConfidenceMedium)
	res, err = Evaluate(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Failed() {
		t.Fatalf("blast radius over the bound on medium dependants must fail: %+v", res.Violations)
	}
}
