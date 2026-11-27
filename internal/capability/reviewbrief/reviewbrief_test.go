package reviewbrief

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func caller(fqn, path string, conf model.Confidence, test bool) impact.Impacted {
	return impact.Impacted{Symbol: capability.Symbol{Name: fqn, FQN: fqn, FilePath: path}, Confidence: conf, IsTest: test}
}

func seed(fqn, path string, direct, indirect []impact.Impacted) impact.Seed {
	return impact.Seed{
		Symbol:     capability.Symbol{Name: fqn, FQN: fqn, FilePath: path},
		ChangeKind: git.ChangeModified,
		Report:     impact.Report{Direct: direct, Indirect: indirect},
	}
}

// diffFixture has one changed symbol for each factor to decide, and two
// that tie on every factor so the path settles them.
func diffFixture() impact.DiffReport {
	exact := func(n int) []impact.Impacted {
		var out []impact.Impacted
		for i := 0; i < n; i++ {
			out = append(out, caller("caller"+string(rune('a'+i)), "c.go", model.ConfidenceExact, false))
		}
		return out
	}
	return impact.DiffReport{
		BaseRev: "main", HeadRev: "HEAD", ConfidenceFloor: "medium", IndexRootPrefix: "svc/",
		Seeds: []impact.Seed{
			// Proven callers decide first: 3 exact callers, and a high and a
			// test caller that are not proof.
			seed("pkg.Hub", "hub.go", append(exact(3),
				caller("pkg.Guess", "g.go", model.ConfidenceHigh, false),
				caller("pkg.TestHub", "hub_test.go", model.ConfidenceExact, true)), nil),
			// Equal callers (1): churn decides.
			seed("pkg.Hot", "hot.go", exact(1), []impact.Impacted{caller("pkg.TestHot", "hot_test.go", model.ConfidenceHigh, true)}),
			seed("pkg.Cold", "cold.go", exact(1), []impact.Impacted{caller("pkg.TestCold", "cold_test.go", model.ConfidenceHigh, true)}),
			// Equal callers (0) and churn (2): untested first.
			seed("pkg.Bare", "bare.go", nil, nil),
			seed("pkg.Covered", "covered.go", nil, []impact.Impacted{caller("pkg.TestCovered", "covered_test.go", model.ConfidenceHigh, true)}),
			// Equal on the first three (0, 0, untested): violations decide,
			// then path.
			seed("pkg.Bad", "z_bad.go", nil, nil),
			seed("pkg.B", "b.go", nil, nil),
			seed("pkg.A", "a.go", nil, nil),
			// A changed test is never untested.
			seed("pkg.TestA", "a_test.go", nil, nil),
		},
	}
}

func fixtureInput() Input {
	return Input{
		Diff:       diffFixture(),
		ChurnKnown: true, ChurnCommits: 500,
		Churn: map[string]int{"hot.go": 9, "cold.go": 1, "bare.go": 2, "covered.go": 2},
		Violations: []Violation{
			{RuleID: "graphlume.policy.forbid-edge", Severity: "error", Path: "svc/z_bad.go", Line: 4, Message: "x"},
			{RuleID: "graphlume.policy.forbid-edge", Severity: "error", Path: "svc/z_bad.go", Line: 9, Message: "y"},
			{RuleID: "graphlume.policy.max-blast-radius", Severity: "warning", Message: "the change reaches 40 symbols"},
			{RuleID: "graphlume.policy.no-new-cycles", Severity: "error", Path: "svc/README.md", Message: "z"},
		},
		PolicyEvaluated: true,
	}
}

func names(es []Entry) []string {
	out := make([]string, 0, len(es))
	for _, e := range es {
		out = append(out, e.FQN)
	}
	return out
}

// TestBriefOrdersByRawFactorsInDeclaredSequence: proven callers, then churn,
// then untested first, then violations, then path; each factor is the raw
// count, not a blend.
func TestBriefOrdersByRawFactorsInDeclaredSequence(t *testing.T) {
	b := Build(fixtureInput())
	want := []string{"pkg.Hub", "pkg.Hot", "pkg.Cold", "pkg.Bare", "pkg.Covered", "pkg.Bad", "pkg.A", "pkg.B", "pkg.TestA"}
	if got := names(b.Entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v\nwant    %v", got, want)
	}
	byFQN := map[string]Entry{}
	for _, e := range b.Entries {
		byFQN[e.FQN] = e
	}
	if e := byFQN["pkg.Hub"]; e.ProvenCallers != 3 || e.Tests != 1 || e.Untested {
		t.Errorf("Hub = %+v; want 3 proven callers (a high one and a test are not proof) and 1 test", e)
	}
	if e := byFQN["pkg.Hot"]; e.Churn != 9 || e.Tests != 1 {
		t.Errorf("Hot = %+v; want churn 9 and 1 test", e)
	}
	if e := byFQN["pkg.Bad"]; e.Violations != 2 || !reflect.DeepEqual(e.Rules, []string{"graphlume.policy.forbid-edge"}) {
		t.Errorf("Bad = %+v; want 2 violations of one rule", e)
	}
	if e := byFQN["pkg.TestA"]; e.Untested || !e.IsTest {
		t.Errorf("TestA = %+v; a changed test is not untested", e)
	}
	if len(b.ChangeWide) != 2 {
		t.Errorf("change-wide violations = %+v; want the blast radius and the one on a file with no changed symbol", b.ChangeWide)
	}
}

// TestBriefIsDeterministic: the same facts in any input order give the same
// brief, byte for byte.
func TestBriefIsDeterministic(t *testing.T) {
	want := Render(Build(fixtureInput()), 0)
	r := rand.New(rand.NewSource(7))
	for i := 0; i < 20; i++ {
		in := fixtureInput()
		r.Shuffle(len(in.Diff.Seeds), func(a, b int) { in.Diff.Seeds[a], in.Diff.Seeds[b] = in.Diff.Seeds[b], in.Diff.Seeds[a] })
		if got := Render(Build(in), 0); got != want {
			t.Fatalf("shuffle %d changed the brief:\n%s\nwant\n%s", i, got, want)
		}
	}
}

// TestBriefUnknownFactorsAreNotZero: churn with no history and violations
// with no policy run are said to be unmeasured, and order nothing.
func TestBriefUnknownFactorsAreNotZero(t *testing.T) {
	in := fixtureInput()
	in.ChurnKnown, in.Churn = false, nil
	in.PolicyEvaluated, in.Violations = false, nil
	b := Build(in)
	text := Render(b, 0)
	for _, want := range []string{"Churn: not measured", "Policy: not evaluated", "churn=? ", "policy_violations=not evaluated"} {
		if !strings.Contains(text, want) {
			t.Errorf("the brief does not say %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "churn=0") || strings.Contains(text, "policy_violations=0") {
		t.Errorf("an unmeasured factor is shown as zero:\n%s", text)
	}
	// Without churn, Hot and Cold tie on it and the path decides.
	got := names(b.Entries)
	if got[1] != "pkg.Cold" || got[2] != "pkg.Hot" {
		t.Errorf("order = %v; with churn unknown, cold.go sorts before hot.go by path", got)
	}
}

// TestBriefHasNoWeightedScore: nothing in the brief can hold a blended
// number. Every factor is an integer count or a flag.
func TestBriefHasNoWeightedScore(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(Entry{}), reflect.TypeOf(Brief{})} {
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if k := f.Type.Kind(); k == reflect.Float32 || k == reflect.Float64 {
				t.Errorf("%s.%s is a %s: the brief orders by raw counts, never a score", typ.Name(), f.Name, k)
			}
			if strings.Contains(strings.ToLower(f.Name), "score") || strings.Contains(strings.ToLower(f.Name), "weight") {
				t.Errorf("%s.%s names a score", typ.Name(), f.Name)
			}
		}
	}
}

// TestRenderStatesTheOrderAndCaps: the text says how it is ordered and how
// many entries it left out.
func TestRenderStatesTheOrderAndCaps(t *testing.T) {
	text := Render(Build(fixtureInput()), 2)
	for _, want := range []string{Order, "1. pkg.Hub (hub.go) modified: proven_callers=3 churn=0 tests=1 policy_violations=0",
		"7 more changed symbol(s) not shown", "the change as a whole: the change reaches 40 symbols"} {
		if !strings.Contains(text, want) {
			t.Errorf("render lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "3. ") {
		t.Errorf("render shows more than the limit:\n%s", text)
	}
}
