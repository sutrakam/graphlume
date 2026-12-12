package policy

import (
	"errors"
	"strings"
	"testing"
)

func intp(n int) *int { return &n }

func TestPolicyHostileEmptyIsValidAndUnconfigured(t *testing.T) {
	var p Policy
	if !p.Empty() {
		t.Fatal("zero Policy must be Empty")
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("empty policy must validate, got %v", err)
	}
	if got := p.Configured(); len(got) != 0 {
		t.Fatalf("Configured() = %v, want none", got)
	}
}

func TestPolicyHostileConfiguredListsEveryRuleInOrder(t *testing.T) {
	p := Policy{
		MaxBlastRadius: &MaxBlastRadius{Symbols: intp(1)},
		NoNewCycles:    &NoNewCycles{},
		Architecture:   &ArchRule{},
		Contracts:      &Contracts{Estate: "e.yml"},
		MaxOutDegree:   &MaxOutDegree{Limit: 1},
		ForbidEdge:     []ForbidEdge{{From: "a/**", To: "b/**"}},
		Acyclic:        &AcyclicPackages{},
	}
	if p.Empty() {
		t.Fatal("configured policy reported Empty")
	}
	got := strings.Join(p.Configured(), ",")
	want := strings.Join([]string{RuleMaxBlastRadius, RuleNoNewCycles, RuleArchitecture, RuleContracts, RuleMaxOutDegree, RuleForbidEdge, RuleAcyclic}, ",")
	if got != want {
		t.Fatalf("Configured() = %s, want %s", got, want)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
}

func TestPolicyHostileValidateCollectsEveryProblem(t *testing.T) {
	many := make([]ForbidEdge, MaxRulesPerList+1)
	for i := range many {
		many[i] = ForbidEdge{From: "a/**", To: "b/**"}
	}
	p := Policy{
		MaxBlastRadius: &MaxBlastRadius{Symbols: intp(-1), Files: intp(-5), MinConfidence: "bogus", Severity: "fatal"},
		NoNewCycles:    &NoNewCycles{Level: "galaxy"},
		Architecture:   &ArchRule{MinConfidence: "nope"},
		Contracts:      &Contracts{Estate: "../../etc", FailOn: []string{"method_mismatch", "weird"}},
		MaxOutDegree:   &MaxOutDegree{Limit: 0, MinConfidence: "zzz"},
		ForbidEdge:     many,
		Acyclic:        &AcyclicPackages{MinConfidence: "q"},
	}
	err := p.Validate()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want *ValidationError, got %T %v", err, err)
	}
	for _, want := range []string{
		`policy.max_blast_radius.severity "fatal"`,
		"policy.max_blast_radius.symbols -1",
		"policy.max_blast_radius.files -5",
		`policy.max_blast_radius.min_confidence "bogus"`,
		`policy.no_new_cycles.level "galaxy"`,
		`policy.architecture.min_confidence "nope"`,
		"policy.contracts.estate",
		`policy.contracts.fail_on[1] "weird"`,
		"policy.max_out_degree.limit 0",
		`policy.max_out_degree.min_confidence "zzz"`,
		"policy.forbid_edge: 65 entries",
		`policy.acyclic_packages.min_confidence "q"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%s", want, err)
		}
	}
	if len(ve.Problems) < 12 || !strings.HasPrefix(err.Error(), "12 problems:") {
		t.Errorf("want 12 listed problems, got %d: %s", len(ve.Problems), err)
	}
}

func TestPolicyHostileValidationErrorSingleProblemIsBare(t *testing.T) {
	e := &ValidationError{Problems: []string{"only one"}}
	if e.Error() != "only one" {
		t.Fatalf("got %q", e.Error())
	}
}

func TestPolicyHostileBlastRadiusNeedsABound(t *testing.T) {
	if err := (Policy{MaxBlastRadius: &MaxBlastRadius{}}).Validate(); err == nil {
		t.Fatal("rule with no bound must be rejected")
	}
	// A bound of zero is a strict, legitimate policy.
	if err := (Policy{MaxBlastRadius: &MaxBlastRadius{Symbols: intp(0)}}).Validate(); err != nil {
		t.Fatalf("zero bound rejected: %v", err)
	}
}

func TestPolicyHostileForbidEdgeBadGlobsAndKinds(t *testing.T) {
	p := Policy{ForbidEdge: []ForbidEdge{
		{From: "", To: "ok/**", Kinds: []string{"CALLS", "CONTAINS"}, MinConfidence: "huge"},
	}}
	err := p.Validate()
	if err == nil {
		t.Fatal("hostile forbid_edge accepted")
	}
	for _, want := range []string{"policy.forbid_edge[0].kinds[1]", `"CONTAINS"`, "min_confidence"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %s", want, err)
		}
	}
	// A huge but legal-sized list at the limit is fine.
	ok := make([]ForbidEdge, MaxRulesPerList)
	for i := range ok {
		ok[i] = ForbidEdge{From: "a/**", To: "b/**"}
	}
	if err := (Policy{ForbidEdge: ok}).Validate(); err != nil {
		t.Fatalf("list at the limit rejected: %v", err)
	}
}

func TestPolicyHostileAcyclicScope(t *testing.T) {
	if err := (Policy{Acyclic: &AcyclicPackages{Scope: "   "}}).Validate(); err != nil {
		t.Fatalf("blank scope means every package: %v", err)
	}
}

func TestPolicyHostileEstatePathProblem(t *testing.T) {
	for _, tc := range []struct {
		in      string
		problem bool
	}{
		{"", true}, {"   ", true}, {"/abs/estate.yml", true}, {"../up.yml", true}, {"a/../../up.yml", true},
		{"..", true}, {".", true}, {"./", true}, {"ci/estate.yml", false}, {"./ci/estate.yml", false},
		{strings.Repeat("a/", 5000) + "e.yml", false},
	} {
		got := EstatePathProblem(tc.in)
		if (got != "") != tc.problem {
			t.Errorf("EstatePathProblem(%q) = %q, problem=%v", tc.in, got, tc.problem)
		}
	}
}

func TestPolicyHostileArchFloorAndSeverityDefault(t *testing.T) {
	if got := (ArchRule{}).Floor(); got != "high" {
		t.Errorf("default error rule floor = %q, want high", got)
	}
	if got := (ArchRule{Severity: SeverityWarning}).Floor(); got != "" {
		t.Errorf("warning rule floor = %q, want none", got)
	}
	if got := (ArchRule{MinConfidence: "low"}).Floor(); got != "low" {
		t.Errorf("explicit floor = %q", got)
	}
	if Severity("").Or() != SeverityError || SeverityWarning.Or() != SeverityWarning {
		t.Error("Severity.Or default wrong")
	}
}

func TestPolicyHostileCatalogueAndRuleID(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Catalogue() {
		if r.Name == "" || r.ID == "" || r.Summary == "" || r.Example == "" {
			t.Errorf("incomplete catalogue entry %+v", r)
		}
		if !strings.HasPrefix(r.ID, "graphlume.policy.") || seen[r.ID] {
			t.Errorf("bad or duplicate id %q", r.ID)
		}
		seen[r.ID] = true
		if RuleID(r.Name) != r.ID {
			t.Errorf("RuleID(%q) = %q", r.Name, RuleID(r.Name))
		}
	}
	if RuleID("nonexistent") != "" || RuleID("") != "" {
		t.Error("unknown rule must give empty id")
	}
}

func TestPolicyHostileSortedKindsDedupes(t *testing.T) {
	got := SortedKinds([]string{"b", "a", "b", "", "a"})
	if strings.Join(got, ",") != ",a,b" {
		t.Fatalf("got %v", got)
	}
	if len(SortedKinds(nil)) != 0 {
		t.Fatal("nil input must give empty output")
	}
}
