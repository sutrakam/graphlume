package mcp

import (
	"strings"
	"testing"
)

// An edit check that did not finish is said to be unfinished: a git status
// that ran out of its budget, or changed files left unhashed, must not let an
// empty answer read as complete.
func TestEditedClauseSaysWhenTheCheckDidNotFinish(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		name     string
		timedOut bool
		fresh    answerFreshness
		want     string
	}{
		{"nothing changed", false, answerFreshness{}, ""},
		{"all hashed, none stale", false, answerFreshness{Checked: 3}, ""},
		{"git status ran out of time", true, answerFreshness{}, "could not be checked"},
		{"files left unhashed", false, answerFreshness{Checked: 1, Unchecked: 2}, "could not be checked"},
		{"a stale file", false, answerFreshness{Stale: []string{"pkg/a.go"}, Checked: 1}, "edited and not re-indexed (such as pkg/a.go)"},
		{"stale wins over unhashed", false, answerFreshness{Stale: []string{"b.go"}, Unchecked: 4}, "1 indexed file(s) were edited"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := editedClause(c.timedOut, c.fresh)
			if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
				t.Errorf("editedClause = %q, want it to contain %q", got, c.want)
			}
		})
	}
}
