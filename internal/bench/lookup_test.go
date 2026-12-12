package bench

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// fakeIndex answers each rung of the lookup ladder from a fixed table and
// records which rungs were asked, so a test can see the ladder's order.
type fakeIndex struct {
	exact     map[string][]registry.SymbolHit
	qualified map[string][]registry.SymbolHit
	fuzzy     map[string][]registry.SymbolHit
	asked     []string
}

func (f *fakeIndex) FindSymbolsByNamePaged(_ context.Context, _ int64, name, _, _ string, limit, _ int) ([]registry.SymbolHit, error) {
	f.asked = append(f.asked, "exact")
	return cut(f.exact[name], limit), nil
}

func (f *fakeIndex) SymbolCandidatesQualified(_ context.Context, _ int64, name string, limit int) ([]registry.SymbolCandidate, int, error) {
	f.asked = append(f.asked, "qualified")
	var out []registry.SymbolCandidate
	for _, h := range cut(f.qualified[name], limit) {
		out = append(out, registry.SymbolCandidate{SymbolHit: h})
	}
	return out, len(f.qualified[name]), nil
}

func (f *fakeIndex) FuzzySymbolsPaged(_ context.Context, _ int64, name, _, _ string, limit, _ int) ([]registry.FuzzyHit, bool, error) {
	f.asked = append(f.asked, "fuzzy")
	var out []registry.FuzzyHit
	for _, h := range cut(f.fuzzy[name], limit) {
		out = append(out, registry.FuzzyHit{SymbolHit: h, Score: 0.9})
	}
	return out, len(f.fuzzy[name]) > limit, nil
}

func cut(h []registry.SymbolHit, limit int) []registry.SymbolHit {
	if limit > 0 && len(h) > limit {
		return h[:limit]
	}
	return h
}

func hit(id int64, name, fqn string) registry.SymbolHit {
	return registry.SymbolHit{ID: id, Name: name, FQN: fqn, Kind: "function", FilePath: strings.SplitN(fqn, ":", 2)[0]}
}

func TestLookupLadderStopsAtTheFirstRungThatAnswers(t *testing.T) {
	idx := &fakeIndex{
		exact:     map[string][]registry.SymbolHit{"Save": {hit(1, "Save", "a/repo.go:Repo.Save")}},
		qualified: map[string][]registry.SymbolHit{"Repo.Save": {hit(1, "Save", "a/repo.go:Repo.Save")}},
		fuzzy:     map[string][]registry.SymbolHit{"sav": {hit(1, "Save", "a/repo.go:Repo.Save")}},
	}
	for _, tc := range []struct {
		query, rung string
		asked       []string
	}{
		{"Save", RungExact, []string{"exact"}},
		{"Repo.Save", RungQualified, []string{"exact", "qualified"}},
		{"sav", RungFuzzy, []string{"exact", "qualified", "fuzzy"}},
		{"nothing", RungNone, []string{"exact", "qualified", "fuzzy"}},
	} {
		idx.asked = nil
		hits, rung, err := LookupSymbol(context.Background(), idx, 1, tc.query)
		if err != nil {
			t.Fatal(err)
		}
		if rung != tc.rung {
			t.Errorf("%q answered by %q, want %q", tc.query, rung, tc.rung)
		}
		if strings.Join(idx.asked, ",") != strings.Join(tc.asked, ",") {
			t.Errorf("%q asked %v, want %v", tc.query, idx.asked, tc.asked)
		}
		if tc.rung != RungNone && len(hits) != 1 {
			t.Errorf("%q returned %d hits, want 1", tc.query, len(hits))
		}
	}
}

func TestLookupDropsRepeatedDefinitions(t *testing.T) {
	h := hit(7, "Save", "a/repo.go:Repo.Save")
	idx := &fakeIndex{fuzzy: map[string][]registry.SymbolHit{"sve": {h, h, hit(8, "Send", "a/m.go:Send")}}}
	hits, _, err := LookupSymbol(context.Background(), idx, 1, "sve")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want the repeated definition once: %+v", len(hits), hits)
	}
}

func TestLookupExpectationGrammar(t *testing.T) {
	h := hit(1, "updateStatus", "src/svc/TransactionService.java:TransactionService.updateStatus")
	for _, tc := range []struct {
		entry string
		want  bool
	}{
		{"updateStatus", true},
		{"updatestatus", false}, // case-sensitive, as names are in the index
		{"TransactionService.updateStatus", true},
		{"Service.updateStatus", false}, // owner must match at a segment boundary
		{"TransactionService.java:TransactionService.updateStatus", true},
		{"svc/TransactionService.java:TransactionService.updateStatus", true},
		{"vc/TransactionService.java:TransactionService.updateStatus", false},
		{"src/svc/TransactionService.java:TransactionService.updateStatus", true},
		{"TransactionService.java:TransactionService", false},
		{"", false},
	} {
		if got := lookupMatches(tc.entry, h); got != tc.want {
			t.Errorf("lookupMatches(%q) = %v, want %v", tc.entry, got, tc.want)
		}
	}
}

func TestScoreLookupPrecisionAndRecallAtOneAndFive(t *testing.T) {
	right := hit(1, "Save", "a/repo.go:Repo.Save")
	other := func(id int64) registry.SymbolHit { return hit(id, "Sav", "b/x.go:Sav") }
	c := LookupCase{ID: "c", Query: "sav", Class: "partial", Expect: []string{"repo.go:Repo.Save"}}

	// The right definition second of three: P@1 0, P@5 1/3 (one right of the
	// three shown), R@5 1.
	r := ScoreLookup(c, []registry.SymbolHit{other(2), right, other(3)}, RungFuzzy)
	if r.PrecisionAt1 != 0 || !near(r.PrecisionAt5, 1.0/3) || r.RecallAt5 != 1 || r.Rank != 2 {
		t.Fatalf("got P@1 %v P@5 %v R@5 %v rank %d", r.PrecisionAt1, r.PrecisionAt5, r.RecallAt5, r.Rank)
	}
	if !r.Passed {
		t.Fatal("a case whose expected definitions are all in the top five passes")
	}

	// The right definition sixth: outside the top five, so nothing scores.
	six := []registry.SymbolHit{other(2), other(3), other(4), other(5), other(6), right}
	r = ScoreLookup(c, six, RungFuzzy)
	if r.PrecisionAt1 != 0 || r.PrecisionAt5 != 0 || r.RecallAt5 != 0 || r.Rank != 6 || r.Passed {
		t.Fatalf("sixth place: got %+v", r)
	}

	// Only the right definition: every rate is 1.
	r = ScoreLookup(c, []registry.SymbolHit{right}, RungExact)
	if r.PrecisionAt1 != 1 || r.PrecisionAt5 != 1 || r.RecallAt5 != 1 {
		t.Fatalf("only the right one: got %+v", r)
	}

	// Nothing returned: zero, not undefined, and the case fails.
	r = ScoreLookup(c, nil, RungNone)
	if r.PrecisionAt1 != 0 || r.PrecisionAt5 != 0 || r.RecallAt5 != 0 || r.Passed || r.Rank != 0 {
		t.Fatalf("nothing returned: got %+v", r)
	}

	// Two expected, one found: R@5 is a half.
	c.Expect = []string{"repo.go:Repo.Save", "Missing"}
	r = ScoreLookup(c, []registry.SymbolHit{right}, RungExact)
	if r.RecallAt5 != 0.5 || r.Passed || len(r.Missing) != 1 || r.Missing[0] != "Missing" {
		t.Fatalf("half recall: got %+v", r)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestSummariseLookupReportsHeldOutApartFromTuning(t *testing.T) {
	results := []LookupResult{
		{CaseID: "b", Class: "typo", PrecisionAt1: 1, PrecisionAt5: 1, RecallAt5: 1, Passed: true},
		{CaseID: "a", Class: "typo", PrecisionAt1: 0, PrecisionAt5: 0.5, RecallAt5: 1, Passed: true},
		{CaseID: "h", Class: "package", HeldOut: true, PrecisionAt1: 0, PrecisionAt5: 0, RecallAt5: 0},
	}
	s := SummariseLookup(results)
	if s.Results[0].CaseID != "a" || s.Results[2].CaseID != "h" {
		t.Fatalf("results not sorted by id: %v", s.Results)
	}
	if s.Tuning.Cases != 2 || !near(s.Tuning.PrecisionAt1, 0.5) || !near(s.Tuning.PrecisionAt5, 0.75) || s.Tuning.RecallAt5 != 1 || s.Tuning.Passed != 2 {
		t.Fatalf("tuning: %+v", s.Tuning)
	}
	if s.HeldOut.Cases != 1 || s.HeldOut.RecallAt5 != 0 {
		t.Fatalf("held out: %+v", s.HeldOut)
	}
	if s.All.Cases != 3 || !near(s.All.PrecisionAt1, 1.0/3) {
		t.Fatalf("all: %+v", s.All)
	}
	if len(s.Classes) != 2 || s.Classes[0].Class != "package" || s.Classes[1].Class != "typo" || s.Classes[1].Cases != 2 {
		t.Fatalf("classes: %+v", s.Classes)
	}
	if _, err := json.Marshal(s); err != nil {
		t.Fatal(err)
	}
}

func TestLoadLookupCasesAndValidate(t *testing.T) {
	src := []byte(`
- id: typo-service
  query: TransactonService
  class: typo
  expect: [TransactionService]
- id: held
  query: x
  class: partial
  held_out: true
  expect: [X]
`)
	cases, err := LoadLookupCases(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 || !cases[1].HeldOut || cases[0].Class != "typo" {
		t.Fatalf("got %+v", cases)
	}
	if err := ValidateLookup(cases); err != nil {
		t.Fatal(err)
	}

	bad := []LookupCase{
		{ID: "", Query: "a", Class: "typo", Expect: []string{"A"}},
		{ID: "d", Query: "a", Class: "typo", Expect: []string{"A"}},
		{ID: "d", Query: " ", Class: "typo", Expect: []string{"A"}},
		{ID: "e", Query: "a", Class: "typo"},
		{ID: "f", Query: "a", Class: "", Expect: []string{"A"}},
	}
	err = ValidateLookup(bad)
	if err == nil {
		t.Fatal("bad cases validated")
	}
	for _, want := range []string{"empty id", "duplicate id", "empty query", "empty expect", "empty class"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
}

func TestIsLookupFileTellsTheTwoCaseShapesApart(t *testing.T) {
	for _, tc := range []struct {
		src     string
		lookup  bool
		wantErr bool
	}{
		{"- id: a\n  task: do a thing\n  expect: [A]\n", false, false},
		{"- id: a\n  query: Foo\n  class: typo\n  expect: [A]\n", true, false},
		{"cases:\n  - id: a\n    query: Foo\n    expect: [A]\n", true, false},
		{`[{"id":"a","query":"Foo","expect":["A"]}]`, true, false},
		{"- id: a\n  query: Foo\n  expect: [A]\n- id: b\n  task: do\n  expect: [B]\n", false, true},
	} {
		got, err := IsLookupFile([]byte(tc.src))
		if (err != nil) != tc.wantErr {
			t.Errorf("%q: err %v, wantErr %v", tc.src, err, tc.wantErr)
			continue
		}
		if err == nil && got != tc.lookup {
			t.Errorf("%q: lookup %v, want %v", tc.src, got, tc.lookup)
		}
	}
}

func TestLookupMarkdownNamesHeldOutAndFailures(t *testing.T) {
	s := SummariseLookup([]LookupResult{
		{CaseID: "a", Query: "Fo|o", Class: "typo", Rung: RungFuzzy, PrecisionAt1: 1, PrecisionAt5: 1, RecallAt5: 1, Passed: true},
		{CaseID: "h", Query: "pkg.Foo", Class: "package", Rung: RungNone, HeldOut: true, Missing: []string{"Foo"}},
	})
	md := s.Markdown()
	for _, want := range []string{"Held out", "precision@1", "recall@5", `Fo\|o`, "| h (held out) |", "package", "## Misses", "`Foo`"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

// TestBundledLookupCaseFilesHoldTwentyCasesAndFiveHeldOut keeps the bundled
// lookup case files loadable, valid and of the size BENCHMARKS.md reports.
func TestBundledLookupCaseFilesHoldTwentyCasesAndFiveHeldOut(t *testing.T) {
	for _, path := range []string{"../../fixtures/bench/payment-lookup.yml", "../../fixtures/bench/self-lookup.yml"} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if lookup, err := IsLookupFile(src); err != nil || !lookup {
			t.Fatalf("%s: not read as a lookup file: %v", path, err)
		}
		cases, err := LoadLookupCases(src)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if err := ValidateLookup(cases); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		held := 0
		for _, c := range cases {
			if c.HeldOut {
				held++
			}
		}
		if len(cases)-held < 15 || len(cases) < 20 || held != 5 {
			t.Errorf("%s: %d cases, %d held out; want at least 20 with exactly 5 held out", path, len(cases), held)
		}
	}
}
