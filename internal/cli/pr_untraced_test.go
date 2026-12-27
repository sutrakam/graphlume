package cli

import (
	"strings"
	"testing"
)

// prVerdictFor commits before, then after (a nil body deletes the file),
// indexes the result and returns what pr-impact prints for the last commit.
func prVerdictFor(t *testing.T, before map[string]string, after map[string]*string) string {
	t.Helper()
	r := newImpactRepo(t)
	var paths []string
	for p, body := range before {
		r.write(t, p, body)
		paths = append(paths, p)
	}
	r.commit(t, "before", paths...)
	paths = nil
	for p, body := range after {
		if body == nil {
			r.remove(t, p)
			continue
		}
		r.write(t, p, *body)
		paths = append(paths, p)
	}
	r.commit(t, "after", paths...)
	for _, step := range []string{"init", "index", "resolve"} {
		if out, err := run(t, r.dir, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	out, err := run(t, r.dir, "pr-impact", "--base", "HEAD~1", "--head", "HEAD")
	if err != nil {
		t.Fatalf("pr-impact: %v\n%s", err, out)
	}
	return out
}

// TestPRGateDoesNotApproveWhatItDidNotTrace: a migration that drops a table,
// an edit of one, and a deleted package still imported were all APPROVE.
func TestPRGateDoesNotApproveWhatItDidNotTrace(t *testing.T) {
	parallelTest(t)
	str := func(s string) *string { return &s }
	mainGo := "package main\n\nimport \"example.com/shop/util\"\n\nfunc main() { util.Run() }\n"
	base := map[string]string{
		"go.mod":       "module example.com/shop\n\ngo 1.21\n",
		"main.go":      mainGo,
		"util/util.go": "package util\n\nfunc Run() {}\n",
		"schema.sql":   "create table accounts (id int);\n\n-- end\n",
		"README.md":    "# shop\n",
	}
	for _, tc := range []struct {
		name, verdict string
		after         map[string]*string
	}{
		{"new migration", "REVIEW", map[string]*string{"002_drop.sql": str("drop table accounts;\n")}},
		{"edited migration", "REVIEW", map[string]*string{"schema.sql": str(base["schema.sql"] + "drop table accounts;\n")}},
		{"migration that creates and drops", "REVIEW", map[string]*string{"003.sql": str("create table ledger (id int);\n\ndrop table accounts;\n")}},
		{"deleted package", "REVIEW", map[string]*string{"util/util.go": nil}},
		{"deleted package beside an edit", "REVIEW", map[string]*string{"util/util.go": nil, "main.go": str(mainGo + "\nfunc other() {}\n")}},
		{"migration named as a test", "REVIEW", map[string]*string{"migrations/test_drop.sql": str("drop table accounts;\n")}},
		{"migration renamed to text", "REVIEW", map[string]*string{"schema.sql": nil, "docs/schema.txt": str(base["schema.sql"])}},
		{"package moved", "REVIEW", map[string]*string{"util/util.go": nil, "other/util.go": str(base["util/util.go"])}},
		{"source made a test", "REVIEW", map[string]*string{"util/util.go": nil, "util/util_test.go": str(base["util/util.go"])}},
		{"file renamed out of the build", "REVIEW", map[string]*string{"util/util.go": nil, "util/util_windows.go": str(base["util/util.go"])}},
		{"documentation", "APPROVE", map[string]*string{"README.md": str("# shop\n\nmore\n")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := prVerdictFor(t, base, tc.after)
			if !strings.Contains(out, "Verdict: "+tc.verdict) {
				t.Errorf("want %s:\n%s", tc.verdict, out)
			}
			if strings.Contains(out, "the range changes no file") {
				t.Errorf("a change of a file reported as none:\n%s", out)
			}
		})
	}
}

func (r *impactRepo) remove(t *testing.T, rel string) {
	t.Helper()
	if _, err := r.wt.Remove(rel); err != nil {
		t.Fatalf("remove %s: %v", rel, err)
	}
}
