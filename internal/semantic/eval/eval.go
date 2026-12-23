// Package eval measures retrieval: recall@k and MRR of lexical, semantic and
// hybrid search over query sets of a natural-language task and the symbols
// it should find (plan §8, the recall gate).
//
// The query sets are written by reading the code, never by running the
// tool, and each query is labelled nl (phrased in words the code does not
// use) or ident (phrased with the code's own identifier words). The gate is
// judged on both: semantic search must help the first without costing the
// second.
//
// The harness itself (harness_test.go) runs only when its environment names
// a built index and a model asset, so `go test ./...` needs neither, nor a
// network, nor Python.
package eval

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
)

// Query kinds.
const (
	// KindNL is a query phrased in words the code does not use for the thing.
	KindNL = "nl"
	// KindIdent is a query that uses the code's identifier words.
	KindIdent = "ident"
)

// Expect is one symbol a query should find: the file that declares it, and
// its name, qualified by its type for a member ("Type.method").
type Expect struct {
	Path   string `json:"path"`
	Symbol string `json:"symbol"`
}

// Query is one task and the symbols it should find.
type Query struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	Query  string   `json:"query"`
	Expect []Expect `json:"expect"`
}

// Set is one corpus's queries.
type Set struct {
	Corpus  string  `json:"corpus"`
	Queries []Query `json:"queries"`
}

// LoadSet reads and validates a query set. Unknown fields are refused, so a
// misspelt "expects" cannot leave a query silently expecting nothing.
func LoadSet(path string) (Set, error) {
	var s Set
	data, err := os.ReadFile(path) // #nosec G304 G703 -- the operator names the query set
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	var problems []string
	for _, q := range s.Queries {
		switch {
		case q.ID == "" || seen[q.ID]:
			problems = append(problems, fmt.Sprintf("query id %q is empty or repeated", q.ID))
		case q.Kind != KindNL && q.Kind != KindIdent:
			problems = append(problems, fmt.Sprintf("%s: kind %q is not nl or ident", q.ID, q.Kind))
		case strings.TrimSpace(q.Query) == "":
			problems = append(problems, q.ID+": empty query")
		case len(q.Expect) == 0:
			problems = append(problems, q.ID+": expects nothing")
		}
		for _, e := range q.Expect {
			if e.Path == "" || e.Symbol == "" {
				problems = append(problems, q.ID+": an expectation without a path or a symbol")
			}
		}
		seen[q.ID] = true
	}
	if len(problems) > 0 {
		return s, fmt.Errorf("%s: %s", path, strings.Join(problems, "; "))
	}
	return s, nil
}

// Hit is one ranked result: a symbol, or the unit holding it.
type Hit struct {
	Kind string `json:"kind,omitempty"`
	Name string `json:"name"`
	FQN  string `json:"fqn,omitempty"`
	Path string `json:"path"`
}

// Matches reports whether h answers e. The file must be the same, and h must
// be the expected symbol, the unit that holds it (the type of an expected
// member: context answers with units), or a member of it (an expected type
// is found by any of its methods). A file item names no symbol.
func (e Expect) Matches(h Hit) bool {
	if h.Path != e.Path || h.Kind == "file" {
		return false
	}
	owner, name := "", e.Symbol
	if i := strings.LastIndex(e.Symbol, "."); i >= 0 {
		owner, name = e.Symbol[:i], e.Symbol[i+1:]
	}
	if h.Name == name && (owner == "" || h.FQN == "" || hasSegment(h.FQN, owner)) {
		return true
	}
	if owner != "" && h.Name == owner {
		return true
	}
	// h is a member of the expected type: the type's name is a whole segment
	// of h's qualified name, just before h's own.
	segs := segments(h.FQN)
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] == e.Symbol && segs[len(segs)-1] == h.Name {
			return true
		}
	}
	return false
}

func hasSegment(fqn, seg string) bool {
	for _, s := range segments(fqn) {
		if s == seg {
			return true
		}
	}
	return false
}

// segments splits a qualified name (pkg.Type.m, pkg.(*Type).m, a::b) into
// its identifier parts.
func segments(fqn string) []string {
	return strings.FieldsFunc(fqn, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$'
	})
}

// Score is one query's result in one arm.
type Score struct {
	// Recall is the share of expected symbols in the top k.
	Recall float64 `json:"recall"`
	// RR is the reciprocal rank of the first expected symbol at any depth,
	// 0 when none is ranked.
	RR float64 `json:"rr"`
	// FirstRank is that rank, 0 when none is ranked.
	FirstRank int `json:"first_rank"`
}

// ScoreSymbols scores a ranked list of symbols or units against q.
func ScoreSymbols(q Query, ranked []Hit, k int) Score {
	return score(len(q.Expect), len(ranked), k, func(e, r int) bool { return q.Expect[e].Matches(ranked[r]) })
}

// ScoreFiles scores a ranked list of files against the distinct files q
// expects.
func ScoreFiles(q Query, ranked []string, k int) Score {
	var files []string
	seen := map[string]bool{}
	for _, e := range q.Expect {
		if !seen[e.Path] {
			seen[e.Path] = true
			files = append(files, e.Path)
		}
	}
	return score(len(files), len(ranked), k, func(e, r int) bool { return ranked[r] == files[e] })
}

func score(nExpect, nRanked, k int, match func(e, r int) bool) Score {
	var s Score
	if nExpect == 0 {
		return s
	}
	found := 0
	for e := 0; e < nExpect; e++ {
		for r := 0; r < nRanked; r++ {
			if !match(e, r) {
				continue
			}
			if r < k {
				found++
			}
			if s.FirstRank == 0 || r+1 < s.FirstRank {
				s.FirstRank = r + 1
			}
			break
		}
	}
	s.Recall = float64(found) / float64(nExpect)
	if s.FirstRank > 0 {
		s.RR = 1 / float64(s.FirstRank)
	}
	return s
}

// Summary aggregates scores, in points (0–100).
type Summary struct {
	N        int     `json:"n"`
	RecallAt float64 `json:"recall_at_k"`
	MRR      float64 `json:"mrr"`
}

// Summarise is the mean recall@k and MRR of scores, in points.
func Summarise(scores []Score) Summary {
	s := Summary{N: len(scores)}
	if s.N == 0 {
		return s
	}
	for _, x := range scores {
		s.RecallAt += x.Recall
		s.MRR += x.RR
	}
	s.RecallAt = 100 * s.RecallAt / float64(s.N)
	s.MRR = 100 * s.MRR / float64(s.N)
	return s
}

// Split divides queries into a tuning half and a held-out half, stratified
// by kind: within each kind, by ascending id, the 1st, 3rd, 5th... go to
// tuning and the rest are held out. It depends only on the ids.
func Split(qs []Query) (tune, held []Query) {
	sorted := append([]Query(nil), qs...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Kind != sorted[j].Kind {
			return sorted[i].Kind < sorted[j].Kind
		}
		return sorted[i].ID < sorted[j].ID
	})
	n := 0
	for i, q := range sorted {
		if i > 0 && q.Kind != sorted[i-1].Kind {
			n = 0
		}
		if n%2 == 0 {
			tune = append(tune, q)
		} else {
			held = append(held, q)
		}
		n++
	}
	return tune, held
}

// OfKind returns the queries of one kind; "" returns all of them.
func OfKind(qs []Query, kind string) []Query {
	if kind == "" {
		return qs
	}
	var out []Query
	for _, q := range qs {
		if q.Kind == kind {
			out = append(out, q)
		}
	}
	return out
}
