package bench

// Symbol lookup: does the name an agent types find the definition it meant?
//
// The retrieval bench (bench.go) scores a task description against the pack
// the context engine assembles. This file scores something smaller and more
// frequent: an agent that already knows roughly what it wants — a type, a
// method — and types its name the way people do. Part of it, the wrong case,
// snake_case for a camelCase name, a typo, Owner.member, package.Name.
//
// It is an ENTITY lookup benchmark. It does not score free-text or semantic
// search over code, which is a design non-goal: the expected answer of every
// case is one or more named definitions, so the score is exact arithmetic over
// a ranked list, not a judgement about relevance.
//
// # The lookup it measures
//
// LookupSymbol walks the ladder the `symbol` action offers an agent, using the
// same registry calls in the same order:
//
//  1. exact: definitions with exactly that name (case-sensitive);
//  2. qualified: when nothing matched exactly, the name read as Owner.member
//     (`.`, `::` or `#`) against each definition's qualified name;
//  3. fuzzy: when neither matched, `match=fuzzy` — a prefix, a substring, the
//     same letters in order or a typo or two away, case ignored.
//
// The first rung that returns anything answers, as it does for the agent: an
// exact hit is never mixed with fuzzy near-misses.
//
// # The rates
//
// For each case the lookup's ranked definitions are scored against `expect`:
//
//   - precision@1 is 1 when the first definition is an expected one;
//   - precision@5 is the share of the definitions shown in the first five that
//     are expected, divided by the number shown (up to five), so a lookup that
//     returns only the right definition scores 1 rather than 0.2;
//   - recall@5 is the share of `expect` entries found in the first five.
//
// A lookup that returns nothing scores 0 on all three. Each rate is a mean
// over cases, reported separately for the held-out cases.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
)

// Rungs of the lookup ladder, as LookupResult.Rung reports them.
const (
	RungExact     = "exact"
	RungQualified = "qualified"
	RungFuzzy     = "fuzzy"
	// RungNone means no rung returned anything.
	RungNone = "none"
)

// lookupTopK is the depth precision@5 and recall@5 are taken at.
const lookupTopK = 5

// lookupFetch is how many definitions each rung is asked for: more than the
// five scored, so a near miss reports the rank it landed at.
const lookupFetch = 20

// LookupCase is one query an agent would type and the definitions it means.
type LookupCase struct {
	ID string `json:"id" yaml:"id"`
	// Query is the text passed to the lookup, as an agent would type it.
	Query string `json:"query" yaml:"query"`
	// Class names the kind of imprecision the query carries: partial, case,
	// snake, camel, typo, qualified, package. Rates are also reported per
	// class, so a class the lookup cannot handle shows as one row of zeros.
	Class string `json:"class" yaml:"class"`
	// Expect are the definitions meant. An entry with a colon is an FQN or an
	// FQN tail at a path-segment boundary (`fuzzy.go:FuzzySymbols`); an entry
	// with a dot is Owner.member; anything else is an exact definition name.
	Expect []string `json:"expect" yaml:"expect"`
	// ExpectNone marks a negative-control / abstention case where 0 hits
	// (no spurious fuzzy/prefix match) is the expected answer.
	ExpectNone bool `json:"expect_none,omitempty" yaml:"expect_none,omitempty"`
	// HeldOut marks a case kept out of any tuning of the lookup, reported
	// apart so a change that fits the tuning cases cannot hide behind them.
	HeldOut bool `json:"held_out,omitempty" yaml:"held_out,omitempty"`
}

// SymbolIndex is the part of the registry the lookup ladder reads.
// *registry.Registry satisfies it.
type SymbolIndex interface {
	FindSymbolsByNamePaged(ctx context.Context, runID int64, name, kind, within string, limit, offset int) ([]registry.SymbolHit, error)
	SymbolCandidatesQualified(ctx context.Context, runID int64, name string, limit int) ([]registry.SymbolCandidate, int, error)
	FuzzySymbolsPaged(ctx context.Context, runID int64, name, kind, within string, limit, offset int) ([]registry.FuzzyHit, bool, error)
}

// LookupSymbol runs query down the ladder and returns the first rung's
// definitions, each once, in the order the rung ranked them.
func LookupSymbol(ctx context.Context, idx SymbolIndex, runID int64, query string) ([]registry.SymbolHit, string, error) {
	q := strings.TrimSpace(query)
	hits, err := idx.FindSymbolsByNamePaged(ctx, runID, q, "", "", lookupFetch, 0)
	if err != nil {
		return nil, "", fmt.Errorf("exact lookup %q: %w", q, err)
	}
	if len(hits) > 0 {
		return distinct(hits), RungExact, nil
	}
	cands, _, err := idx.SymbolCandidatesQualified(ctx, runID, q, lookupFetch)
	if err != nil {
		return nil, "", fmt.Errorf("qualified lookup %q: %w", q, err)
	}
	if len(cands) > 0 {
		for _, c := range cands {
			hits = append(hits, c.SymbolHit)
		}
		return distinct(hits), RungQualified, nil
	}
	fz, _, err := idx.FuzzySymbolsPaged(ctx, runID, q, "", "", lookupFetch, 0)
	if err != nil {
		return nil, "", fmt.Errorf("fuzzy lookup %q: %w", q, err)
	}
	if len(fz) > 0 {
		for _, h := range fz {
			hits = append(hits, h.SymbolHit)
		}
		return distinct(hits), RungFuzzy, nil
	}
	return nil, RungNone, nil
}

// distinct keeps the first occurrence of each definition.
func distinct(hits []registry.SymbolHit) []registry.SymbolHit {
	seen := make(map[int64]bool, len(hits))
	out := make([]registry.SymbolHit, 0, len(hits))
	for _, h := range hits {
		if seen[h.ID] {
			continue
		}
		seen[h.ID] = true
		out = append(out, h)
	}
	return out
}

// lookupMatches applies the expectation grammar to one definition.
//
// Case-sensitive, as names are in the index: the point of a wrong-case query
// is that the lookup finds the definition spelled correctly.
func lookupMatches(entry string, h registry.SymbolHit) bool {
	if entry == "" {
		return false
	}
	if strings.Contains(entry, ":") {
		return pathSuffix(h.FQN, entry)
	}
	if strings.Contains(entry, ".") {
		return h.Name == entry[strings.LastIndex(entry, ".")+1:] && registry.MatchesFQN(h.FQN, entry)
	}
	return h.Name == entry
}

// LookupResult is one scored lookup case.
type LookupResult struct {
	CaseID  string `json:"case_id"`
	Query   string `json:"query"`
	Class   string `json:"class"`
	HeldOut bool   `json:"held_out,omitempty"`
	// Rung is the ladder rung that answered, RungNone when none did.
	Rung string `json:"rung"`
	// Returned is how many distinct definitions the rung returned.
	Returned int `json:"returned"`
	// Top are the first five definitions' FQNs, in rank order.
	Top []string `json:"top"`
	// Rank is the 1-based rank of the first expected definition, 0 when none
	// was returned at any rank.
	Rank int `json:"rank"`
	// Found and Missing partition Expect by whether the entry is in the top five.
	Found   []string `json:"found"`
	Missing []string `json:"missing"`

	PrecisionAt1 float64 `json:"precision_at_1"`
	PrecisionAt5 float64 `json:"precision_at_5"`
	RecallAt5    float64 `json:"recall_at_5"`
	// Passed is true when every expected entry is in the top five.
	Passed bool `json:"passed"`
}

// ScoreLookup scores the ranked definitions a lookup returned for c.
func ScoreLookup(c LookupCase, hits []registry.SymbolHit, rung string) LookupResult {
	r := LookupResult{
		CaseID: c.ID, Query: c.Query, Class: c.Class, HeldOut: c.HeldOut, Rung: rung,
		Returned: len(hits), Top: []string{}, Found: []string{}, Missing: []string{},
	}
	relevant := func(h registry.SymbolHit) bool {
		for _, e := range c.Expect {
			if lookupMatches(e, h) {
				return true
			}
		}
		return false
	}
	for i, h := range hits {
		if r.Rank == 0 && relevant(h) {
			r.Rank = i + 1
		}
	}
	top := hits
	if len(top) > lookupTopK {
		top = top[:lookupTopK]
	}
	right := 0
	for _, h := range top {
		r.Top = append(r.Top, h.FQN)
		if relevant(h) {
			right++
		}
	}
	if len(top) > 0 {
		r.PrecisionAt5 = float64(right) / float64(len(top))
		if relevant(top[0]) {
			r.PrecisionAt1 = 1
		}
	}
	for _, e := range c.Expect {
		found := false
		for _, h := range top {
			if lookupMatches(e, h) {
				found = true
				break
			}
		}
		if found {
			r.Found = append(r.Found, e)
		} else {
			r.Missing = append(r.Missing, e)
		}
	}
	if len(c.Expect) > 0 {
		r.RecallAt5 = float64(len(r.Found)) / float64(len(c.Expect))
	}
	sort.Strings(r.Found)
	sort.Strings(r.Missing)
	if c.ExpectNone {
		r.Passed = len(hits) == 0
		return r
	}
	r.Passed = len(c.Expect) > 0 && len(r.Missing) == 0
	return r
}

// LookupRates are the mean rates over a set of cases.
type LookupRates struct {
	Cases        int     `json:"cases"`
	Passed       int     `json:"passed"`
	PrecisionAt1 float64 `json:"precision_at_1"`
	PrecisionAt5 float64 `json:"precision_at_5"`
	RecallAt5    float64 `json:"recall_at_5"`
}

// ClassRates are the rates over one class of query.
type ClassRates struct {
	Class string `json:"class"`
	LookupRates
}

// LookupSuite is a scored set of lookup cases.
type LookupSuite struct {
	Results []LookupResult `json:"results"`
	// Tuning are the cases a lookup change may be tuned against; HeldOut are
	// the rest; All is both.
	Tuning  LookupRates  `json:"tuning"`
	HeldOut LookupRates  `json:"held_out"`
	All     LookupRates  `json:"all"`
	Classes []ClassRates `json:"classes"`
}

// SummariseLookup sorts results by case ID and computes the rates.
func SummariseLookup(results []LookupResult) LookupSuite {
	sorted := make([]LookupResult, len(results))
	copy(sorted, results)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].CaseID < sorted[j].CaseID })

	s := LookupSuite{Results: sorted, Classes: []ClassRates{}}
	var tuning, held []LookupResult
	byClass := map[string][]LookupResult{}
	for _, r := range sorted {
		if r.HeldOut {
			held = append(held, r)
		} else {
			tuning = append(tuning, r)
		}
		byClass[r.Class] = append(byClass[r.Class], r)
	}
	s.Tuning, s.HeldOut, s.All = ratesOf(tuning), ratesOf(held), ratesOf(sorted)
	classes := make([]string, 0, len(byClass))
	for c := range byClass {
		classes = append(classes, c)
	}
	sort.Strings(classes)
	for _, c := range classes {
		s.Classes = append(s.Classes, ClassRates{Class: c, LookupRates: ratesOf(byClass[c])})
	}
	return s
}

func ratesOf(rs []LookupResult) LookupRates {
	out := LookupRates{Cases: len(rs)}
	if len(rs) == 0 {
		return out
	}
	for _, r := range rs {
		if r.Passed {
			out.Passed++
		}
		out.PrecisionAt1 += r.PrecisionAt1
		out.PrecisionAt5 += r.PrecisionAt5
		out.RecallAt5 += r.RecallAt5
	}
	n := float64(len(rs))
	out.PrecisionAt1 /= n
	out.PrecisionAt5 /= n
	out.RecallAt5 /= n
	return out
}

// Markdown renders a lookup suite as a report.
func (s LookupSuite) Markdown() string {
	var b strings.Builder
	b.WriteString("# Symbol lookup bench\n\n")
	if len(s.Results) == 0 {
		b.WriteString("No cases were scored.\n")
		return b.String()
	}
	b.WriteString("| Set | Cases | Passed | precision@1 | precision@5 | recall@5 |\n")
	b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: |\n")
	row := func(name string, r LookupRates) {
		fmt.Fprintf(&b, "| %s | %d | %d | %s | %s | %s |\n", cell(name), r.Cases, r.Passed,
			formatRecall(r.PrecisionAt1), formatRecall(r.PrecisionAt5), formatRecall(r.RecallAt5))
	}
	row("Tuning", s.Tuning)
	row("Held out", s.HeldOut)
	row("All", s.All)
	for _, c := range s.Classes {
		row("class "+c.Class, c.LookupRates)
	}

	b.WriteString("\n| Case | Query | Class | Rung | Rank | P@1 | P@5 | R@5 |\n")
	b.WriteString("| --- | --- | --- | --- | ---: | ---: | ---: | ---: |\n")
	for _, r := range s.Results {
		id := r.CaseID
		if r.HeldOut {
			id += " (held out)"
		}
		fmt.Fprintf(&b, "| %s | `%s` | %s | %s | %d | %s | %s | %s |\n", cell(id), cell(r.Query), cell(r.Class),
			r.Rung, r.Rank, formatRecall(r.PrecisionAt1), formatRecall(r.PrecisionAt5), formatRecall(r.RecallAt5))
	}

	var missed []LookupResult
	for _, r := range s.Results {
		if !r.Passed {
			missed = append(missed, r)
		}
	}
	if len(missed) == 0 {
		return b.String()
	}
	b.WriteString("\n## Misses\n\n")
	for _, r := range missed {
		fmt.Fprintf(&b, "- %s `%s`: not in the top five: %s", cell(r.CaseID), cell(r.Query), codeList(r.Missing))
		if len(r.Top) > 0 {
			fmt.Fprintf(&b, "; first returned `%s`", cell(r.Top[0]))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// LoadLookupCases reads lookup cases from YAML or JSON, with the same limits
// and shapes (a bare list, or a list under "cases") as LoadCases.
func LoadLookupCases(src []byte) ([]LookupCase, error) {
	src, err := checkCaseFile(src)
	if err != nil {
		return nil, err
	}
	cases, err := decodeList[LookupCase](src)
	if err != nil {
		return nil, err
	}
	if len(cases) == 0 {
		return nil, errors.New("bench: case file contains no cases")
	}
	return cases, nil
}

// IsLookupFile reports whether a case file holds lookup cases (each with a
// query) rather than retrieval cases (each with a task). A file mixing the
// two is an error: half of it would be silently skipped.
func IsLookupFile(src []byte) (bool, error) {
	src, err := checkCaseFile(src)
	if err != nil {
		return false, err
	}
	type shape struct {
		Task  string `json:"task" yaml:"task"`
		Query string `json:"query" yaml:"query"`
	}
	entries, err := decodeList[shape](src)
	if err != nil {
		return false, err
	}
	var tasks, queries int
	for _, e := range entries {
		if strings.TrimSpace(e.Task) != "" {
			tasks++
		}
		if strings.TrimSpace(e.Query) != "" {
			queries++
		}
	}
	if tasks > 0 && queries > 0 {
		return false, fmt.Errorf("bench: case file mixes %d retrieval case(s) (task) with %d lookup case(s) (query); put them in separate files", tasks, queries)
	}
	return queries > 0, nil
}

// ValidateLookup rejects lookup cases that cannot measure anything,
// reporting every problem at once.
func ValidateLookup(cases []LookupCase) error {
	var problems []error
	seen := make(map[string]int, len(cases))
	for i, c := range cases {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			problems = append(problems, fmt.Errorf("case %d: empty id", i))
		} else if first, dup := seen[id]; dup {
			problems = append(problems, fmt.Errorf("case %d: duplicate id %q, first used by case %d", i, id, first))
		} else {
			seen[id] = i
		}
		if strings.TrimSpace(c.Query) == "" {
			problems = append(problems, fmt.Errorf("case %d (%q): empty query", i, c.ID))
		}
		if strings.TrimSpace(c.Class) == "" {
			problems = append(problems, fmt.Errorf("case %d (%q): empty class", i, c.ID))
		}
		if len(c.Expect) == 0 && !c.ExpectNone {
			problems = append(problems, fmt.Errorf("case %d (%q): empty expect list, the case would measure nothing", i, c.ID))
		}
		for j, e := range c.Expect {
			if strings.TrimSpace(e) == "" {
				problems = append(problems, fmt.Errorf("case %d (%q): expect[%d] is blank", i, c.ID, j))
			}
		}
	}
	return errors.Join(problems...)
}
