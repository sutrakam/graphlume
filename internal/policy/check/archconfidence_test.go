package check

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

func archReport() architecture.Report {
	return architecture.Report{Violations: []architecture.Violation{
		{RuleID: "r", From: "ui", To: "db", Kind: "calls", FilePath: "a.go", Line: 1, Confidence: "exact"},
		{RuleID: "r", From: "ui", To: "db", Kind: "calls", FilePath: "b.go", Line: 2, Confidence: "medium"},
		{RuleID: "r", From: "ui", To: "db", Kind: "calls", FilePath: "c.go", Line: 3, Confidence: "low"},
	}}
}

func TestArchitectureErrorsNeedHighConfidenceByDefault(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	vs := archViolations(policy.ArchRule{Severity: policy.SeverityError}, archReport())
	if len(vs) != 3 {
		t.Fatalf("%d violations, want 3: a violation below the floor is still reported", len(vs))
	}
	want := []policy.Severity{policy.SeverityError, policy.SeverityWarning, policy.SeverityWarning}
	for i, v := range vs {
		if v.Severity != want[i] {
			t.Errorf("%s (%s): severity %s, want %s", v.Path, v.Confidence, v.Severity, want[i])
		}
	}
	if !strings.Contains(vs[1].Message, "below min_confidence high") {
		t.Errorf("message does not say why it does not fail: %q", vs[1].Message)
	}
}

func TestArchitectureMinConfidenceIsConfigurable(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	vs := archViolations(policy.ArchRule{Severity: policy.SeverityError, MinConfidence: "medium"}, archReport())
	if vs[1].Severity != policy.SeverityError || vs[2].Severity != policy.SeverityWarning {
		t.Fatalf("severities %s, %s; want error for medium and warning for low", vs[1].Severity, vs[2].Severity)
	}
}

// With the switch off, min_confidence does not apply and exact and medium edges
// keep the rule's severity. A `low` edge does not: a policy never fails on one,
// whatever the switch says (see TestArchitectureLowEdgeNeverErrorsWithTheSwitchOff),
// so the low violation is left out here.
func TestArchitectureUnchangedWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	for _, v := range archViolations(policy.ArchRule{Severity: policy.SeverityError}, archReport())[:2] {
		if v.Severity != policy.SeverityError {
			t.Fatalf("%s: %s, want error: the switch is off", v.Path, v.Severity)
		}
	}
}
