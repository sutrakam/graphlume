package check

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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
