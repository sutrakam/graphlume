package report

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/impact"
)

// TestUntracedImpactIsNotApproved: a change whose impact could not be traced
// is not approved for want of findings.
func TestUntracedImpactIsNotApproved(t *testing.T) {
	in := VerdictInput{Config: DefaultReviewConfig(), ChangedFiles: []string{"db/0042_drop.sql"}, UntracedImpact: "nothing was traced"}
	if v := ComputeVerdict(in); v.Verdict != VerdictReview || !strings.Contains(strings.Join(v.Reasons, " "), "nothing was traced") {
		t.Errorf("verdict = %+v; want REVIEW with the reason", v)
	}
	for _, p := range []string{"tests/drop.sql", "docs/drop.sql", "db/test_drop.sql"} {
		in.ChangedFiles = []string{p}
		if v := ComputeVerdict(in); v.Verdict != VerdictReview {
			t.Errorf("%s = %+v; want REVIEW", p, v)
		}
	}
	in.ChangedFiles = []string{"README.md", "docs/guide.md"}
	if v := ComputeVerdict(in); v.Verdict != VerdictApprove {
		t.Errorf("a documentation change = %+v; want APPROVE", v)
	}
}

// TestNoneRiskSaysWhy: "none" has two causes, and "the range changes no file"
// is only one of them.
func TestNoneRiskSaysWhy(t *testing.T) {
	r := &impact.DiffReport{ChangedFiles: []string{"schema.sql"}}
	r.Risk.Level = impact.LevelNone
	r.Risk.Factors = []impact.Factor{{Name: "changes_outside_definitions", Detail: "1 changed file(s), whose changed lines fall in no indexed definition"}}
	got := impactSummary(r)
	if strings.Contains(got, "changes no file") || !strings.Contains(got, "fall in no indexed definition") {
		t.Errorf("summary = %q", got)
	}
	r.ChangedFiles, r.Risk.Factors = nil, []impact.Factor{{Name: "no_changes", Detail: "the range changes no file"}}
	if got := impactSummary(r); !strings.Contains(got, "the range changes no file") {
		t.Errorf("summary of an empty range = %q", got)
	}
}
