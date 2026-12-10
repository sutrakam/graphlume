package report

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/verify"
)

func TestVerdictBlockOnPolicyFail(t *testing.T) {
	in := VerdictInput{
		Policy:       &PolicyResult{Violations: []PolicyViolation{{RuleID: "P1", Severity: "error"}}},
		ChangedFiles: []string{"internal/a.go"},
		Config:       DefaultReviewConfig(),
	}
	v := ComputeVerdict(in)
	if v.Verdict != VerdictBlock || !strings.Contains(strings.Join(v.Reasons, " "), "policy") {
		t.Fatalf("got %+v", v)
	}
	in.Config.BlockOnPolicyErrors = false
	if got := ComputeVerdict(in).Verdict; got != VerdictReview {
		t.Fatalf("policy block switched off: got %s", got)
	}
	g := ComputeVerdict(VerdictInput{Guard: []GuardFinding{{Severity: "block"}}, ChangedFiles: []string{"a.go"}, Config: DefaultReviewConfig()})
	if g.Verdict != VerdictBlock {
		t.Fatalf("guard block: got %+v", g)
	}
	_ = verify.Report{}
}

func TestVerdictDocsOnlyApprove(t *testing.T) {
	v := ComputeVerdict(VerdictInput{
		Policy:       &PolicyResult{Violations: []PolicyViolation{{Severity: "warning"}}},
		ChangedFiles: []string{"docs/a.md", "README.md", "internal/x_test.go"},
		Config:       DefaultReviewConfig(),
	})
	if v.Verdict != VerdictApprove || !strings.Contains(v.Reasons[0], "no code impact") {
		t.Fatalf("got %+v", v)
	}
	w := ComputeVerdict(VerdictInput{
		Policy:       &PolicyResult{Violations: []PolicyViolation{{Severity: "warning"}}},
		ChangedFiles: []string{"internal/x.go"},
		Config:       DefaultReviewConfig(),
	})
	if w.Verdict != VerdictReview {
		t.Fatalf("a code change with a warning: got %+v", w)
	}
}
