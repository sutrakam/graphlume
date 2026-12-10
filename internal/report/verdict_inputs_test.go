package report

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/compat"
)

// TestVerdictWithholdsApproveOnApproximateCompatOrDownstream pins that an
// approximate impact, a compatibility break and broken downstream repos each
// keep a change from APPROVE.
func TestVerdictWithholdsApproveOnApproximateCompatOrDownstream(t *testing.T) {
	base := VerdictInput{Config: DefaultReviewConfig(), ChangedFiles: []string{"a.go"}}
	if v := ComputeVerdict(base); v.Verdict != VerdictApprove {
		t.Fatalf("clean change: %s, want APPROVE", v.Verdict)
	}
	cases := map[string]func(*VerdictInput){
		"approximate": func(in *VerdictInput) { in.ApproximateImpact = "index built at abc" },
		"compat":      func(in *VerdictInput) { in.Compat = compat.Breaking },
		"risky":       func(in *VerdictInput) { in.Compat = compat.Risky },
		"downstream":  func(in *VerdictInput) { in.DownstreamRepos = 2 },
	}
	for name, set := range cases {
		in := base
		set(&in)
		v := ComputeVerdict(in)
		if v.Verdict == VerdictApprove {
			t.Errorf("%s: APPROVE, want it withheld (%v)", name, v.Reasons)
		}
	}
	in := base
	in.Compat = compat.Safe
	if v := ComputeVerdict(in); v.Verdict != VerdictApprove {
		t.Errorf("compat SAFE: %s, want APPROVE", v.Verdict)
	}
	in = base
	in.Compat = compat.Breaking
	if v := ComputeVerdict(in); !strings.Contains(strings.Join(v.Reasons, ";"), "BREAKING") {
		t.Errorf("compat reason missing: %v", v.Reasons)
	}
}

// TestApplyCompatToVerdict pins that report pr --verdict --compat does not
// show APPROVE beside a BREAKING compat card.
func TestApplyCompatToVerdict(t *testing.T) {
	v := ApplyCompat(Verdict{Verdict: VerdictApprove, Reasons: []string{"ok"}}, &compat.Report{Verdict: compat.Breaking})
	if v.Verdict != VerdictReview {
		t.Fatalf("ApplyCompat = %+v, want REVIEW", v)
	}
	v = ApplyCompat(Verdict{Verdict: VerdictBlock, Reasons: []string{"x"}}, &compat.Report{Verdict: compat.Breaking})
	if v.Verdict != VerdictBlock {
		t.Fatalf("BLOCK must stay BLOCK: %+v", v)
	}
}
