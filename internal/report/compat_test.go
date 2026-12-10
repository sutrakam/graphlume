package report

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/compat"
)

func TestCompatFindingsAndPRSection(t *testing.T) {
	rep := compat.Report{Verdict: compat.Breaking, Breaking: 1, Safe: 1, Changes: []compat.Change{
		{Rule: compat.RuleRoute, Verdict: compat.Breaking, Subject: "route GET /a", Message: "route removed", Path: "api.go", Line: 3, Readers: []string{"web/app.ts:load"}},
		{Rule: compat.RuleSQL, Verdict: compat.Safe, Subject: "table t", Message: "table added"},
	}}
	f := CompatFindings(rep)
	if len(f) != 1 || f[0].Severity != "high" || f[0].RuleID != "compat.route" || !strings.Contains(f[0].Message, "web/app.ts:load") {
		t.Fatalf("findings = %+v", f)
	}
	if got := BuildSARIF("t", f); len(got.Runs) != 1 || len(got.Runs[0].Results) != 1 {
		t.Fatalf("sarif = %+v", got)
	}
	out := RenderPR(PRInput{Compat: &rep})
	if !strings.Contains(out, "| Compatibility | BREAKING: 1 breaking") || !strings.Contains(out, "### Compatibility") {
		t.Fatalf("PR comment lacks the compat section:\n%s", out)
	}
	if strings.Contains(RenderPR(PRInput{}), "Compatibility") {
		t.Fatal("no compat input must render no compat row")
	}
}
