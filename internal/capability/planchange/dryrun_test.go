package planchange

import (
	"context"
	"strings"
	"testing"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func dryRunFixture(t *testing.T) (capability.Deps, int64, *registry.Registry) {
	t.Helper()
	deps, runID := captest.Build(t,
		[]captest.Sym{
			captest.S(1, "Charge", "billing/charge.go").Export(),
			captest.S(2, "Checkout", "web/checkout.go"),
			captest.S(3, "Retry", "jobs/retry.go"),
			captest.S(4, "Audit", "audit/audit.go"),
		},
		[]captest.Edge{
			captest.E(2, 1).WithConf(model.ConfidenceExact),
			captest.E(3, 1).WithConf(model.ConfidenceMedium),
			captest.E(4, 1).WithConf(model.ConfidenceLow),
		},
		captest.Refs{Resolved: 10})
	reg, ok := deps.Registry.(*registry.Registry)
	if !ok {
		t.Fatalf("captest registry is %T", deps.Registry)
	}
	return deps, runID, reg
}

// A planned symbol or file the index does not hold is reported as not in
// the index, with the three reasons it may not be, and never stops the rest
// of the plan from being answered.
func TestDryRunMissingTargetSaysNotInIndex(t *testing.T) {
	deps, runID, reg := dryRunFixture(t)
	rep, err := PlanEdit(context.Background(), deps, runID, DryRunRequest{
		Symbols: []string{"Charge", "ChargeV2", "Charge"},
		Files:   []string{"./billing/charge.go", "billing/new_ledger.go"},
		Data:    reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Missing{
		{Target: "ChargeV2", Kind: "symbol", Reason: "not in index (new, excluded, or misspelled)"},
		{Target: "billing/new_ledger.go", Kind: "file", Reason: "not in index (new, excluded, or misspelled)"},
	}
	if len(rep.Missing) != len(want) {
		t.Fatalf("missing = %+v, want %+v", rep.Missing, want)
	}
	for i := range want {
		if rep.Missing[i] != want[i] {
			t.Errorf("missing[%d] = %+v, want %+v", i, rep.Missing[i], want[i])
		}
	}
	for _, m := range rep.Missing {
		for _, word := range []string{"hallucinat", "does not exist", "invalid"} {
			if strings.Contains(m.Reason, word) {
				t.Errorf("a missing target is called %q: %+v", word, m)
			}
		}
	}
	if len(rep.Symbols) != 1 || rep.Symbols[0].Target.Name != "Charge" {
		t.Fatalf("planned symbols = %+v, want Charge once", rep.Symbols)
	}
	if got := strings.Join(rep.Files, ","); got != "billing/charge.go" {
		t.Errorf("planned files = %s, want billing/charge.go", got)
	}
	var unknown bool
	for _, u := range rep.Unknowns {
		unknown = unknown || strings.Contains(u, "2 planned target(s) are not in index")
	}
	if !unknown {
		t.Errorf("the unknowns do not count the missing targets: %v", rep.Unknowns)
	}

	_, err = PlanEdit(context.Background(), deps, runID, DryRunRequest{Symbols: []string{" "}, Data: reg})
	if err == nil {
		t.Error("a dry run with no planned target was accepted")
	}
}

// The plan keeps the proven and high callers, counts the rest, and joins
// the policy rules governing the planned files and the sibling worktrees
// editing them.
func TestDryRunCombinesCallersPolicyAndSiblings(t *testing.T) {
	deps, runID, reg := dryRunFixture(t)
	sib := acquiregit.SiblingWorktree{Path: "/work/other", Branch: "feature/x"}
	rep, err := PlanEdit(context.Background(), deps, runID, DryRunRequest{
		Symbols: []string{"Charge"},
		Data:    reg,
		Policy: policy.Policy{
			MaxOutDegree: &policy.MaxOutDegree{Scope: "billing", Limit: 10},
			ForbidEdge:   []policy.ForbidEdge{{From: "web/**", To: "db/**"}},
		},
		Siblings: acquiregit.SiblingEdits{Checked: 1, Files: map[string][]acquiregit.SiblingWorktree{
			"billing/charge.go": {sib}, "web/checkout.go": {sib},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ps := rep.Symbols[0]
	if len(ps.Callers) != 1 || ps.Callers[0].Caller.Name != "Checkout" || ps.BelowHigh != 2 {
		t.Errorf("callers = %+v below high %d, want Checkout and 2", ps.Callers, ps.BelowHigh)
	}
	if len(rep.PolicyRules) != 1 || rep.PolicyRules[0].Rule != policy.RuleMaxOutDegree {
		t.Errorf("policy rules = %+v, want max_out_degree only", rep.PolicyRules)
	}
	if len(rep.SiblingConflicts) != 1 || rep.SiblingConflicts[0].File != "billing/charge.go" {
		t.Errorf("sibling conflicts = %+v, want billing/charge.go only", rep.SiblingConflicts)
	}
	if len(rep.Missing) != 0 || rep.Tables == nil || rep.ConfigKeys == nil || rep.Contracts == nil {
		t.Errorf("an answered plan has missing %v or nil lists: %+v", rep.Missing, rep)
	}
}
