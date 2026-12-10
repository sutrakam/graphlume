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

func verifyWith(d string, standings ...string) *VerifyInput {
	v := &VerifyInput{}
	v.Disposition = verify.Disposition(d)
	for _, st := range standings {
		v.Findings = append(v.Findings, verify.Finding{Standing: verify.Standing(st)})
	}
	return v
}

func TestVerdictVerifyThresholds(t *testing.T) {
	base := VerdictInput{ChangedFiles: []string{"internal/a.go"}, Config: DefaultReviewConfig()}

	in := base
	in.Verify = verifyWith("findings", "fact")
	if v := ComputeVerdict(in); v.Verdict != VerdictBlock || !strings.Contains(strings.Join(v.Reasons, " "), "verify: 1 fact") {
		t.Fatalf("verify fact: got %+v", v)
	}
	in.Config.BlockVerifyFacts = 2
	if v := ComputeVerdict(in).Verdict; v == VerdictBlock {
		t.Fatalf("one fact under a threshold of 2 blocked")
	}
	in.Config.BlockVerifyFacts = 0
	in.Verify = verifyWith("findings", "fact", "fact", "fact")
	if v := ComputeVerdict(in).Verdict; v == VerdictBlock {
		t.Fatalf("threshold 0 switches the fact block off")
	}

	in = base
	in.Verify = verifyWith("findings", "lead")
	if v := ComputeVerdict(in); v.Verdict != VerdictReview || !strings.Contains(strings.Join(v.Reasons, " "), "verify: 1 lead") {
		t.Fatalf("verify lead: got %+v", v)
	}
	in.Config.ReviewVerifyLeads = 2
	if v := ComputeVerdict(in).Verdict; v != VerdictApprove {
		t.Fatalf("one lead under a threshold of 2: got %s", v)
	}

	in = base
	in.Verify = verifyWith("unverified")
	if v := ComputeVerdict(in); v.Verdict != VerdictReview || !strings.Contains(strings.Join(v.Reasons, " "), "nothing was verified") {
		t.Fatalf("unverified: got %+v", v)
	}
}

func TestVerdictReviewOnWarningsOff(t *testing.T) {
	in := VerdictInput{
		Policy:       &PolicyResult{Violations: []PolicyViolation{{Severity: "warning"}}},
		Guard:        []GuardFinding{{Severity: "warn"}},
		ChangedFiles: []string{"internal/a.go"},
		Config:       DefaultReviewConfig(),
	}
	in.Config.ReviewOnWarnings = false
	if v := ComputeVerdict(in); v.Verdict != VerdictApprove {
		t.Fatalf("warnings with review_on_warnings off: got %+v", v)
	}
}

func TestParseReviewConfigNoDocument(t *testing.T) {
	for _, src := range []string{"# only a comment\n", "---\n", "---\n# c\n"} {
		cfg, err := ParseReviewConfig([]byte(src))
		if err != nil || cfg != DefaultReviewConfig() {
			t.Fatalf("%q: got %+v, %v", src, cfg, err)
		}
	}
}
