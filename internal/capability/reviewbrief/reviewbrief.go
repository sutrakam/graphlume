// Package reviewbrief orders the symbols a change touched for a reviewer.
//
// # Factors, not a score
//
// Each changed symbol carries four raw factors, each shown as it was
// measured:
//
//   - proven callers: direct callers whose edge a compiler proved (exact),
//     tests excluded. What breaks if the change is wrong, counted only
//     where it is certain.
//   - churn: how many recent commits touched the symbol's file. Code that
//     changes often is where a change collides with someone else's.
//   - tests: how many tests reach the symbol at the diff's confidence
//     floor. A changed symbol no test reaches is untested.
//   - policy violations: how many of the repository's own policy rules the
//     change breaks in the symbol's file.
//
// The order is lexicographic over those factors, in that sequence: more
// proven callers first; among equals, more churn; then untested before
// tested; then more violations; then path, line and name, so the order is
// total and the same index always gives the same brief. There is no
// weighted formula: a weight is an opinion about how a caller count trades
// against a churn count, and stated as a number it reads as a measurement.
// The reviewer sees the four numbers and the rule that ordered them.
//
// An unknown factor is said to be unknown, never zero: churn without a git
// history and violations without a policy run are reported as not measured,
// and then order nothing.
package reviewbrief

import (
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Violation is one policy violation, in repository-relative paths, as
// `graphlume policy check --format=json` reports it.
type Violation struct {
	RuleID   string `json:"rule_id"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
}

// Input is what a brief is built from. Nothing here is read by this
// package; the caller measures, the brief orders.
type Input struct {
	Diff impact.DiffReport

	// Churn maps index-relative paths to commit counts; ChurnKnown says it
	// was measured at all, over ChurnCommits commits.
	Churn        map[string]int
	ChurnKnown   bool
	ChurnCommits int

	// Violations are the policy run's findings; PolicyEvaluated says a run
	// happened and evaluated at least one rule.
	Violations      []Violation
	PolicyEvaluated bool
}

// Entry is one changed symbol and its factors.
type Entry struct {
	Name       string `json:"name"`
	FQN        string `json:"fqn"`
	Path       string `json:"path"`
	ChangeKind string `json:"change_kind"`
	// IsTest marks a changed test. It is never untested: it is the test.
	IsTest bool `json:"is_test,omitempty"`

	ProvenCallers int  `json:"proven_callers"`
	Churn         int  `json:"churn"`
	Tests         int  `json:"tests"`
	Untested      bool `json:"untested"`
	Violations    int  `json:"policy_violations"`
	// Rules are the rule ids of the violations, sorted, each once.
	Rules []string `json:"rules,omitempty"`
}

// Brief is the ordered list and what it could not measure.
type Brief struct {
	Base    string  `json:"base"`
	Head    string  `json:"head"`
	Entries []Entry `json:"entries"`

	ChurnKnown      bool `json:"churn_known"`
	ChurnCommits    int  `json:"churn_commits,omitempty"`
	PolicyEvaluated bool `json:"policy_evaluated"`

	// ChangeWide are violations that name no changed symbol's file: about
	// the change as a whole (a blast radius), or about a file the change
	// touched without changing an indexed symbol in it.
	ChangeWide []Violation `json:"change_wide,omitempty"`

	// Floor is the confidence the diff's reach (and so Tests) was read at.
	Floor string `json:"floor,omitempty"`
}

// Build measures nothing: it reads each changed symbol's factors off its
// inputs and orders the result.
func Build(in Input) Brief {
	b := Brief{
		Base: in.Diff.BaseRev, Head: in.Diff.HeadRev,
		ChurnKnown: in.ChurnKnown, ChurnCommits: in.ChurnCommits,
		PolicyEvaluated: in.PolicyEvaluated, Floor: in.Diff.ConfidenceFloor,
	}
	byFile := map[string][]Violation{}
	seedFiles := map[string]bool{}
	for _, s := range in.Diff.Seeds {
		seedFiles[in.Diff.IndexRootPrefix+s.FilePath] = true
	}
	for _, v := range in.Violations {
		if v.Path != "" && seedFiles[v.Path] {
			byFile[v.Path] = append(byFile[v.Path], v)
			continue
		}
		b.ChangeWide = append(b.ChangeWide, v)
	}
	for _, s := range in.Diff.Seeds {
		e := Entry{
			Name: s.Name, FQN: s.FQN, Path: s.FilePath, ChangeKind: string(s.ChangeKind),
			IsTest:        capability.IsTestPath(s.FilePath),
			ProvenCallers: provenCallers(s.Report.Direct),
			Tests:         reachingTests(s.Report),
		}
		if in.ChurnKnown {
			e.Churn = in.Churn[s.FilePath]
		}
		e.Untested = !e.IsTest && e.Tests == 0
		rules := map[string]bool{}
		for _, v := range byFile[in.Diff.IndexRootPrefix+s.FilePath] {
			e.Violations++
			rules[v.RuleID] = true
		}
		for r := range rules {
			e.Rules = append(e.Rules, r)
		}
		sort.Strings(e.Rules)
		b.Entries = append(b.Entries, e)
	}
	sort.SliceStable(b.Entries, func(i, j int) bool { return Less(b.Entries[i], b.Entries[j]) })
	return b
}

// Less is the brief's order: proven callers, then churn, then untested
// first, then policy violations, each compared as a raw count, and then
// path and name so no two entries tie.
func Less(a, b Entry) bool {
	switch {
	case a.ProvenCallers != b.ProvenCallers:
		return a.ProvenCallers > b.ProvenCallers
	case a.Churn != b.Churn:
		return a.Churn > b.Churn
	case a.Untested != b.Untested:
		return a.Untested
	case a.Violations != b.Violations:
		return a.Violations > b.Violations
	case a.Path != b.Path:
		return a.Path < b.Path
	case a.Name != b.Name:
		return a.Name < b.Name
	}
	return a.FQN < b.FQN
}

// provenCallers counts the direct callers a compiler proved, tests excluded.
func provenCallers(direct []impact.Impacted) int {
	seen := map[string]bool{}
	for _, d := range direct {
		if d.IsTest || d.Confidence != model.ConfidenceExact {
			continue
		}
		seen[d.FQN+"\x00"+d.FilePath] = true
	}
	return len(seen)
}

// reachingTests counts the distinct tests among what reaches the symbol.
func reachingTests(r impact.Report) int {
	seen := map[string]bool{}
	for _, list := range [][]impact.Impacted{r.Direct, r.Indirect} {
		for _, d := range list {
			if d.IsTest {
				seen[d.FQN+"\x00"+d.FilePath] = true
			}
		}
	}
	return len(seen)
}

// Order is the sentence that says how the list is ordered.
const Order = "Ordered by proven callers (exact, tests excluded), then churn (commits touching the file), " +
	"then untested before tested, then policy violations, each compared as a raw count; then by path " +
	"and name. No weighted score."

// Render writes the brief as text, at most limit entries (0 is all), and
// says how many it left out.
func Render(b Brief, limit int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Review brief for %s..%s: %d changed symbol(s).\n%s\n", b.Base, b.Head, len(b.Entries), Order)
	if !b.ChurnKnown {
		sb.WriteString("Churn: not measured (no git history was readable); it orders nothing here.\n")
	} else {
		fmt.Fprintf(&sb, "Churn: commits among the last %d that touched the file.\n", b.ChurnCommits)
	}
	if !b.PolicyEvaluated {
		sb.WriteString("Policy: not evaluated (no policy rule ran); violations order nothing here.\n")
	}
	if b.Floor != "" {
		fmt.Fprintf(&sb, "Tests: tests that reach the symbol at confidence %s or above.\n", b.Floor)
	}
	shown := b.Entries
	if limit > 0 && len(shown) > limit {
		shown = shown[:limit]
	}
	for i, e := range shown {
		churn := "?"
		if b.ChurnKnown {
			churn = fmt.Sprint(e.Churn)
		}
		tests := fmt.Sprint(e.Tests)
		switch {
		case e.IsTest:
			tests += " (is a test)"
		case e.Untested:
			tests += " (untested)"
		}
		policy := "not evaluated"
		if b.PolicyEvaluated {
			policy = fmt.Sprint(e.Violations)
			if len(e.Rules) > 0 {
				policy += " [" + strings.Join(e.Rules, ", ") + "]"
			}
		}
		fmt.Fprintf(&sb, "%d. %s (%s) %s: proven_callers=%d churn=%s tests=%s policy_violations=%s\n",
			i+1, e.FQN, e.Path, e.ChangeKind, e.ProvenCallers, churn, tests, policy)
	}
	if n := len(b.Entries) - len(shown); n > 0 {
		fmt.Fprintf(&sb, "%d more changed symbol(s) not shown; call changes with kind=changed to page through them.\n", n)
	}
	for _, v := range b.ChangeWide {
		where := "the change as a whole"
		if v.Path != "" {
			where = v.Path
			if v.Line > 0 {
				where += fmt.Sprintf(":%d", v.Line)
			}
		}
		fmt.Fprintf(&sb, "Policy %s (%s) on %s: %s\n", v.RuleID, v.Severity, where, v.Message)
	}
	return sb.String()
}
