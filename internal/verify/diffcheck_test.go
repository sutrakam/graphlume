package verify

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/compile"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// fakeReader returns the facts registered for a file's exact content.
type fakeReader map[string]SourceFacts

func (r fakeReader) Read(_ context.Context, _ string, src []byte) (SourceFacts, error) {
	return r[string(src)], nil
}

// fakeGraph answers from fixed tables keyed by path and name.
type fakeGraph struct {
	callers  map[string]CallerSet
	tests    map[string]TestSet
	upstream map[string][]string
}

func (g fakeGraph) Callers(_ context.Context, path, name string, floor model.Confidence) (CallerSet, error) {
	cs := g.callers[path+"#"+name]
	var kept []Caller
	for _, c := range cs.Callers {
		if c.Confidence.AtLeast(floor) {
			kept = append(kept, c)
		} else {
			cs.BelowFloor++
		}
	}
	cs.Callers = kept
	return cs, nil
}

func (g fakeGraph) Tests(_ context.Context, path, name string) (TestSet, error) {
	return g.tests[path+"#"+name], nil
}

func (g fakeGraph) Upstream(_ context.Context, path, name string, _ model.Confidence) ([]string, error) {
	return g.upstream[path+"#"+name], nil
}

type fakePolicy PolicyReport

func (p fakePolicy) Check(context.Context) (PolicyReport, error) { return PolicyReport(p), nil }

func fn(name string, params int, decl, body string) Definition {
	return Definition{Name: name, Kind: string(model.KindFunction), Line: 3,
		Params: model.KnownArity(params), Declaration: decl, Body: body}
}

func modified(path, before, after string) FileChange {
	return FileChange{Path: path, Status: ChangeModified,
		Before: []byte(before), BeforeRead: true, After: []byte(after), AfterRead: true}
}

func diffVerify(t *testing.T, changes []FileChange, r SourceReader, g IndexGraph, opts ...Option) Report {
	t.Helper()
	paths := make([]string, 0, len(changes))
	for _, c := range changes {
		paths = append(paths, c.Path)
	}
	opts = append([]Option{WithChanges(changes, r)}, opts...)
	if g != nil {
		opts = append(opts, WithIndexGraph(g))
	}
	rep, err := New(opts...).Verify(context.Background(), compile.Contract{}, paths)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func findingsOf(rep Report, k Kind) []Finding {
	var out []Finding
	for _, f := range rep.Findings {
		if f.Kind == k {
			out = append(out, f)
		}
	}
	return out
}

// A caller proven at exact is a fact, one at high a lead, and one in a
// changed file is not reported; a caller below the floor is counted.
func TestBrokenCallerStandingFollowsTheEdge(t *testing.T) {
	r := fakeReader{
		"v1": {Parsed: true, Definitions: []Definition{fn("Save", 1, "func Save(id string) error", "a")}},
		"v2": {Parsed: true, Definitions: []Definition{fn("Save", 2, "func Save(id string, n int) error", "b")}},
	}
	g := fakeGraph{callers: map[string]CallerSet{"store.go#Save": {Found: true, Callers: []Caller{
		{Name: "Place", Path: "service.go", Line: 3, Confidence: model.ConfidenceExact},
		{Name: "Retry", Path: "retry.go", Line: 9, Confidence: model.ConfidenceHigh},
		{Name: "Same", Path: "store.go", Line: 12, Confidence: model.ConfidenceExact},
		{Name: "Guess", Path: "guess.go", Line: 1, Confidence: model.ConfidenceLow},
	}}}}
	rep := diffVerify(t, []FileChange{modified("store.go", "v1", "v2")}, r, g)

	got := findingsOf(rep, KindBrokenCaller)
	if len(got) != 2 {
		t.Fatalf("broken callers = %+v, want Place and Retry", got)
	}
	if got[0].Symbol != "Place" || got[0].Standing != StandingFact {
		t.Errorf("first = %+v, want Place as a fact", got[0])
	}
	if got[1].Symbol != "Retry" || got[1].Standing != StandingLead {
		t.Errorf("second = %+v, want Retry as a lead", got[1])
	}
	if rep.Disposition != DispositionFail {
		t.Errorf("disposition = %s, want fail on an exact broken caller", rep.Disposition)
	}
	var updated, below bool
	for _, e := range rep.Excluded {
		updated = updated || (strings.Contains(e.Reason, "own file is in the change") && e.Count == 1)
		below = below || (strings.Contains(e.Reason, "weaker than") && e.Count == 1)
	}
	if !updated || !below {
		t.Errorf("exclusions = %+v, want the changed-file caller and the low caller counted", rep.Excluded)
	}
}

// A removed definition breaks its callers as surely as a changed one.
func TestRemovedDefinitionBreaksItsCallers(t *testing.T) {
	r := fakeReader{
		"v1": {Parsed: true, Definitions: []Definition{fn("Save", 1, "func Save(id string) error", "a")}},
		"v2": {Parsed: true},
	}
	g := fakeGraph{callers: map[string]CallerSet{"store.go#Save": {Found: true, Callers: []Caller{
		{Name: "Place", Path: "service.go", Line: 3, Confidence: model.ConfidenceExact},
	}}}}
	rep := diffVerify(t, []FileChange{modified("store.go", "v1", "v2")}, r, g)
	got := findingsOf(rep, KindBrokenCaller)
	if len(got) != 1 || !strings.Contains(got[0].Summary, "removed") {
		t.Fatalf("broken callers = %+v, want Place of the removed Save", got)
	}
}

// A changed signature the index does not hold has unresolved callers: an
// unknown, never a clean answer and never a finding.
func TestChangedSignatureNotInIndexIsUnresolved(t *testing.T) {
	r := fakeReader{
		"v1": {Parsed: true, Definitions: []Definition{fn("Save", 1, "func Save(id string) error", "a")}},
		"v2": {Parsed: true, Definitions: []Definition{fn("Save", 2, "func Save(id string, n int) error", "b")}},
	}
	rep := diffVerify(t, []FileChange{modified("store.go", "v1", "v2")}, r, fakeGraph{})
	if n := len(findingsOf(rep, KindBrokenCaller)); n != 0 {
		t.Fatalf("%d broken callers reported for a definition the index does not hold", n)
	}
	if !unknownsMention(rep, "unresolved, not absent") {
		t.Errorf("unknowns do not say the callers are unresolved: %+v", rep.Unknowns)
	}
}

// A side that could not be read concludes nothing.
func TestUnreadSideConcludesNothing(t *testing.T) {
	r := fakeReader{"v2": {Parsed: true, Definitions: []Definition{fn("Save", 2, "func Save(id string, n int) error", "b")}}}
	c := FileChange{Path: "store.go", Status: ChangeModified, After: []byte("v2"), AfterRead: true}
	rep := diffVerify(t, []FileChange{c}, r, fakeGraph{})
	if len(rep.Findings) != 0 {
		t.Fatalf("findings from a file whose before side was never read: %+v", rep.Findings)
	}
	if rep.Disposition != DispositionUnverified {
		t.Errorf("disposition = %s, want unverified", rep.Disposition)
	}
}

// A new definition no edited test names is untested; a changed one the
// index finds an untouched test for is not; an edited test that names a
// caller of a changed definition reaches it.
func TestTestReachUsesEditedTextForEditedTests(t *testing.T) {
	test := func(name string, refs ...string) Definition {
		return Definition{Name: name, Kind: string(model.KindTest), Line: 5, Body: name + strings.Join(refs, ","),
			Test: true, References: refs}
	}
	r := fakeReader{
		"s1": {Parsed: true, Definitions: []Definition{fn("Save", 1, "d", "a"), fn("Load", 1, "d", "a")}},
		"s2": {Parsed: true, Definitions: []Definition{fn("Save", 1, "d", "b"), fn("Load", 1, "d", "b"), fn("Fresh", 0, "d", "c")}},
		"t1": {Parsed: true, Definitions: []Definition{test("TestA", "Place"), test("TestB", "Other")}},
		"t2": {Parsed: true, Definitions: []Definition{test("TestA", "Place", "x"), test("TestB", "Other", "x")}},
	}
	g := fakeGraph{
		tests: map[string]TestSet{
			"store.go#Save": {Found: true, Tests: []CoveringTest{{Name: "TestKeep", Path: "keep_test.go"}}},
			"store.go#Load": {Found: true, Tests: []CoveringTest{{Name: "TestB", Path: "store_test.go"}}},
		},
		upstream: map[string][]string{"store.go#Save": {"Place"}},
	}
	rep := diffVerify(t, []FileChange{modified("store.go", "s1", "s2"), modified("store_test.go", "t1", "t2")}, r, g)

	untested := map[string]bool{}
	for _, f := range findingsOf(rep, KindUntestedChange) {
		untested[f.Symbol] = true
	}
	if !untested["Fresh"] || !untested["Load"] || untested["Save"] || len(untested) != 2 {
		t.Errorf("untested = %v, want Fresh (new, unnamed) and Load (its only test was edited away), not Save", untested)
	}
	unreached := findingsOf(rep, KindUnreachedTest)
	if len(unreached) != 1 || unreached[0].Symbol != "TestB" {
		t.Errorf("unreached = %+v, want only TestB: TestA names Place, which calls Save", unreached)
	}
	for _, f := range rep.Findings {
		if f.Standing != StandingLead {
			t.Errorf("%s is %s; test reach is never a proof", f.Kind, f.Standing)
		}
	}
}

// New writes and keys are compared by name; a write or key that was there
// before is not new, and nothing the reader returns about values exists.
func TestNewWritesAndKeysAreComparedByName(t *testing.T) {
	r := fakeReader{
		"a": {Parsed: true, TableWrites: []TableWrite{{Table: "orders", Symbol: "Save", Line: 4}},
			ConfigKeys: []ConfigKey{{Name: "DB_URL", Line: 2}}},
		"b": {Parsed: true, TableWrites: []TableWrite{{Table: "ORDERS", Symbol: "Save", Line: 5}, {Table: "refunds", Symbol: "Save", Line: 6, Certain: true}},
			ConfigKeys: []ConfigKey{{Name: "DB_URL", Line: 2}, {Name: "REFUND_LIMIT", Line: 3}}},
	}
	rep := diffVerify(t, []FileChange{modified("store.go", "a", "b")}, r, nil)
	w := findingsOf(rep, KindNewTableWrite)
	k := findingsOf(rep, KindNewConfigKey)
	if len(w) != 1 || !strings.Contains(w[0].Summary, "refunds") || w[0].Confidence != model.ConfidenceHigh {
		t.Errorf("new writes = %+v, want refunds at high", w)
	}
	if len(k) != 1 || k[0].Symbol != "REFUND_LIMIT" {
		t.Errorf("new keys = %+v, want REFUND_LIMIT", k)
	}
	if rep.Disposition != DispositionAdvisory {
		t.Errorf("disposition = %s, want advisory: new facts are leads", rep.Disposition)
	}
}

// A credential file in the change is a fact, an env template a lead, and a
// removed credential file nothing.
func TestSecretPathsByStanding(t *testing.T) {
	changes := []FileChange{
		{Path: ".env", Status: ChangeAdded, After: []byte("k"), AfterRead: true},
		{Path: ".env.example", Status: ChangeModified, Before: []byte("k"), BeforeRead: true, After: []byte("k"), AfterRead: true},
		{Path: "keys/old.pem", Status: ChangeDeleted, Before: []byte("k"), BeforeRead: true},
	}
	rep := diffVerify(t, changes, fakeReader{}, nil)
	got := findingsOf(rep, KindSecretPath)
	if len(got) != 2 {
		t.Fatalf("secret paths = %+v, want .env and .env.example", got)
	}
	for _, f := range got {
		want := StandingLead
		if f.Path == ".env" {
			want = StandingFact
		}
		if f.Standing != want {
			t.Errorf("%s standing %s, want %s", f.Path, f.Standing, want)
		}
	}
}

// Only a policy violation in a changed file is attributed, and only an
// error-severity one on an exact edge is a fact.
func TestPolicyViolationsAttributedToTheChange(t *testing.T) {
	p := fakePolicy{Evaluated: []string{"forbid_edge"}, Violations: []PolicyViolation{
		{RuleID: "GL-P006", Severity: "error", Message: "api -> db", Path: "api.go", Line: 3, Confidence: model.ConfidenceExact},
		{RuleID: "GL-P006", Severity: "error", Message: "api -> db", Path: "web.go", Line: 7, Confidence: model.ConfidenceHigh},
		{RuleID: "GL-P006", Severity: "error", Message: "old", Path: "elsewhere.go", Line: 1, Confidence: model.ConfidenceExact},
	}, NotEvaluated: []string{"Policy rule no_new_cycles compares two revisions"}}
	changes := []FileChange{modified("api.go", "x", "y"), modified("web.go", "x", "y")}
	rep := diffVerify(t, changes, fakeReader{}, nil, WithPolicy(p))
	got := findingsOf(rep, KindPolicyViolation)
	if len(got) != 2 || got[0].Path != "api.go" || got[0].Standing != StandingFact || got[1].Standing != StandingLead {
		t.Fatalf("policy findings = %+v, want api.go as a fact and web.go as a lead", got)
	}
	if !unknownsMention(rep, "no_new_cycles") {
		t.Errorf("a rule that did not run is not stated: %+v", rep.Unknowns)
	}
}

// With no file contents, A to C are rows that say they were not asked.
func TestDiffQuestionsAreRowsWhenNotAsked(t *testing.T) {
	rep, err := New().Verify(context.Background(), compile.Contract{}, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range rep.Questions {
		switch q.ID {
		case QuestionBrokenCallers, QuestionTestReach, QuestionDataConfig:
			if q.Asked || q.Detail == "" {
				t.Errorf("%s: asked %v detail %q, want not asked and a reason", q.ID, q.Asked, q.Detail)
			}
		}
	}
	if rep.Disposition != DispositionUnverified {
		t.Errorf("disposition = %s, want unverified", rep.Disposition)
	}
}
