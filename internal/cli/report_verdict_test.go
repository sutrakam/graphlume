package cli

import (
	"strings"
	"testing"
)

// TestReportPRVerdictAloneAndBesideCompat pins that --verdict is an input on
// its own, and that a BREAKING compat card beside a saved APPROVE does not
// lead the comment with APPROVE.
func TestReportPRVerdictAloneAndBesideCompat(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	dir := t.TempDir()
	v := writeJSONFixture(t, dir, "verdict.json", `{"verdict":{"verdict":"APPROVE","reasons":["no blocking or review findings"]}}`)
	out, err := run(t, root, "report", "pr", "--verdict", v)
	if err != nil {
		t.Fatalf("report pr --verdict alone: %v", err)
	}
	if !strings.Contains(out, "APPROVE") {
		t.Errorf("verdict missing:\n%s", out)
	}
	c := writeJSONFixture(t, dir, "compat.json", `{"verdict":"BREAKING","breaking":1,"risky":0,"safe":0,"changes":[]}`)
	out, err = run(t, root, "report", "pr", "--verdict", v, "--compat", c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "APPROVE") || !strings.Contains(out, "REVIEW") {
		t.Errorf("APPROVE shown beside a BREAKING compat card:\n%s", out)
	}
}
