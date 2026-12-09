package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestNoChangeRiskLevelIsNone: a range with no changes has risk level
// "none" in pr-impact's Markdown and in ci check's JSON, not an empty level
// rendered as "**** risk".
func TestNoChangeRiskLevelIsNone(t *testing.T) {
	parallelTest(t)
	r := newImpactRepo(t)
	r.write(t, "svc/user.go", "package svc\nfunc Name() string { return \"a\" }\n")
	r.commit(t, "initial commit")
	for _, step := range []string{"init", "index", "resolve"} {
		if out, err := run(t, r.dir, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	out, err := run(t, r.dir, "pr-impact", "--base", "HEAD")
	if err != nil {
		t.Fatalf("pr-impact: %v\n%s", err, out)
	}
	if strings.Contains(out, "****") || !strings.Contains(out, "**none** risk") {
		t.Errorf("pr-impact over no changes:\n%s", out)
	}
	out, err = run(t, r.dir, "--json", "ci", "check", "--base", "HEAD")
	if err != nil {
		t.Fatalf("ci check: %v\n%s", err, out)
	}
	if strings.Contains(out, `"level": ""`) || strings.Contains(out, `"level":""`) {
		t.Errorf("ci check JSON has an empty risk level:\n%s", out)
	}
	var doc any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if !strings.Contains(out, `"none"`) {
		t.Errorf("ci check JSON does not name the level none:\n%s", out)
	}
}
