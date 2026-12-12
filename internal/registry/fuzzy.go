package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// FuzzyHit is a definition whose name resembles the query, with how closely.
type FuzzyHit struct {
	SymbolHit
	// Score is in (0, 1]: 1 for the same name, lower for a prefix, a substring,
	// a subsequence or a name a typo or two away.
	Score float64
}

// SuggestionMinScore is the lowest score worth offering as "did you mean". An
// explicit fuzzy search keeps everything above fuzzyMinScore; a suggestion no
// one asked for must be one the reader would plausibly have meant.
const SuggestionMinScore = 0.75

// fuzzyMinScore is the lowest score a name keeps. Below it a name resembles
// the query only by chance: a handful of shared letters.
const fuzzyMinScore = 0.5

// fuzzyTrigramCap bounds the trigrams of the query used to fetch candidate
// names, and fuzzyNamesPerTrigram bounds the names each one brings. Together
// they keep the work flat however large the index is.
const (
	fuzzyTrigramCap      = 8
	fuzzyNamesPerTrigram = 3000
)

// FuzzySymbols finds definitions whose names resemble name: a prefix, a
// substring, the same letters in order, or a name a typo or two away. It is
// the "did you mean" behind an exact lookup that found nothing, and what
// `symbol --fuzzy` asks for. The exact lookup stays exact (FindSymbolsByName):
// fuzzy matching there would flood an agent's context with near-misses.
//
// Candidates are the names that share a three-letter run with the query, so a
// misspelling still finds the name it was meant for; they are ranked in
// memory and the best `limit` names' definitions are returned, best first.
func (r *Registry) FuzzySymbols(ctx context.Context, runID int64, name, kind string, limit int) ([]FuzzyHit, error) {
	if limit <= 0 {
		limit = 10
	}
	q := store.FoldName(strings.TrimSpace(name))
	if q == "" {
		return nil, nil
	}

	names, err := r.fuzzyCandidateNames(ctx, runID, q, kind)
	if err != nil {
		return nil, err
	}
	type scored struct {
		name  string
		score float64
	}
	var ranked []scored
	for _, n := range names {
		if s := FuzzyScore(q, n); s >= fuzzyMinScore {
			ranked = append(ranked, scored{n, s})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].name < ranked[j].name
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	var out []FuzzyHit
	for _, c := range ranked {
		hits, err := r.FindSymbolsByName(ctx, runID, c.name, kind, 3)
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			out = append(out, FuzzyHit{SymbolHit: h, Score: c.score})
		}
	}
	return out, nil
}

// fuzzyCandidateNames returns the distinct names that share a trigram with q.
// A query shorter than three letters has no trigram: it takes the names that
// start with it. Each trigram brings at most fuzzyNamesPerTrigram names, in
// name order.
//
// The run's names are read in one pass and matched here. A LIKE '%abc%' can
// use no index, so each trigram asked of the store walked every definition of
// the run and read each one's row for its folded name and kind: eight trigrams
// were eight walks, 1.5 s on a 58,000-definition index, for what one walk
// answers.
func (r *Registry) fuzzyCandidateNames(ctx context.Context, runID int64, q, kind string) ([]string, error) {
	query := `SELECT DISTINCT s.name, s.name_fold FROM symbols s
	           WHERE s.index_run_id = ? AND s.kind <> 'file'`
	args := []any{runID}
	if kind != "" {
		query += ` AND s.kind = ?`
		args = append(args, kind)
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: fuzzy candidates for %q: %w", q, err)
	}
	var all []foldedName
	for rows.Next() {
		var f foldedName
		if err := rows.Scan(&f.name, &f.fold); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("registry: fuzzy candidates for %q: %w", q, err)
		}
		if f.fold == "" {
			// No folded form yet: matched on the ASCII-lowered name, as
			// SQLite's lower() would.
			f.fold = asciiLower(f.name)
		}
		all = append(all, f)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: fuzzy candidates for %q: %w", q, err)
	}
	// Sorted here rather than in SQL, so the read stays on the covering
	// idx_symbols_fold (migration 0048) and needs no sort step there.
	sort.Slice(all, func(i, j int) bool {
		if all[i].name != all[j].name {
			return all[i].name < all[j].name
		}
		return all[i].fold < all[j].fold
	})

	return matchCandidates(all, fuzzyPatterns(q), fuzzyNamesPerTrigram), nil
}

// foldedName is a definition name and its folded form.
type foldedName struct{ name, fold string }

// matchCandidates returns the names whose folded form matches a pattern, each
// pattern taking at most perPattern names in name order (all is sorted by
// name). One walk over each name's three-letter windows answers every
// trigram at once.
func matchCandidates(all []foldedName, pats []fuzzyPattern, perPattern int) []string {
	if len(pats) == 0 {
		return nil
	}
	tri := make(map[string]int, len(pats))
	for i, p := range pats {
		if !p.prefix {
			tri[p.text] = i
		}
	}
	taken := make([]int, len(pats))
	var names []string
	var bounds []int
	for k := 0; k < len(all); {
		// Rows of one name (a folded and an unfolded one) count once.
		name := all[k].name
		var mask uint64
		for ; k < len(all) && all[k].name == name; k++ {
			fold := all[k].fold
			for i, p := range pats {
				if p.prefix && strings.HasPrefix(fold, p.text) {
					mask |= 1 << i
				}
			}
			if len(tri) == 0 {
				continue
			}
			bounds = bounds[:0]
			for b := range fold {
				bounds = append(bounds, b)
			}
			bounds = append(bounds, len(fold))
			for w := 0; w+3 < len(bounds); w++ {
				if i, ok := tri[fold[bounds[w]:bounds[w+3]]]; ok {
					mask |= 1 << i
				}
			}
		}
		keep := false
		for i := range pats {
			if mask&(1<<i) != 0 && taken[i] < perPattern {
				taken[i]++
				keep = true
			}
		}
		if keep {
			names = append(names, name)
		}
	}
	return names
}

// asciiLower lowers ASCII letters only, as SQLite's lower() does.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// fuzzyPattern is a trigram a name must contain, or for a query shorter than
// three letters the start a name must have.
type fuzzyPattern struct {
	text   string
	prefix bool
}

// fuzzyPatterns are the patterns that fetch candidates for q: its distinct
// trigrams, at most fuzzyTrigramCap of them, or q itself as a prefix when it
// is shorter than three letters.
func fuzzyPatterns(q string) []fuzzyPattern {
	runes := []rune(q)
	if len(runes) < 3 {
		return []fuzzyPattern{{text: q, prefix: true}}
	}
	seen := map[string]struct{}{}
	var out []fuzzyPattern
	for i := 0; i+3 <= len(runes) && len(out) < fuzzyTrigramCap; i++ {
		tri := string(runes[i : i+3])
		if _, dup := seen[tri]; dup {
			continue
		}
		seen[tri] = struct{}{}
		out = append(out, fuzzyPattern{text: tri})
	}
	return out
}

// FuzzyScore says how closely name resembles query, from 0 (not at all) to 1
// (the same). Case is ignored. In falling order of score: the same name, a
// name the query starts, a name containing the query, a name holding the
// query's letters in order, and a name within a typo or two (one edit per four
// letters, at least one).
func FuzzyScore(query, name string) float64 {
	q := store.FoldName(query)
	n := store.FoldName(name)
	if q == "" || n == "" {
		return 0
	}
	if q == n {
		return 1
	}
	// A longer name is a weaker match for the same query: the query covers less
	// of it.
	cover := float64(len([]rune(q))) / float64(len([]rune(n)))
	switch {
	case strings.HasPrefix(n, q):
		return 0.8 + 0.15*cover
	case strings.Contains(n, q):
		return 0.65 + 0.15*cover
	}
	best := 0.0
	// The same letters in order are a resemblance only where they fill most of
	// the name: in a long name almost any short query is a subsequence.
	if len([]rune(q)) >= 4 && cover >= 0.5 && isSubsequence(q, n) {
		best = 0.5 + 0.15*cover
	}
	maxEdits := len([]rune(q)) / 4
	if maxEdits < 1 {
		maxEdits = 1
	}
	if d := editDistance([]rune(q), []rune(n)); d <= maxEdits {
		longer := len([]rune(n))
		if l := len([]rune(q)); l > longer {
			longer = l
		}
		if s := 0.9 * (1 - float64(d)/float64(longer)); s > best {
			best = s
		}
	}
	return best
}

// isSubsequence reports whether q's letters occur in n in order.
func isSubsequence(q, n string) bool {
	qr := []rune(q)
	i := 0
	for _, c := range n {
		if i < len(qr) && qr[i] == c {
			i++
		}
	}
	return i == len(qr)
}

// editDistance is the optimal-string-alignment distance: insertions, deletions,
// substitutions and the swap of two neighbouring letters, each one edit.
func editDistance(a, b []rune) int {
	prev2 := make([]int, len(b)+1)
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			v := min3(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				if t := prev2[j-2] + 1; t < v {
					v = t
				}
			}
			cur[j] = v
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

// NearNames returns up to limit distinct indexed names that plausibly were
// meant by name (score at least SuggestionMinScore), best first, for an exact
// lookup that found nothing. The work is held to deadline: when it runs out the
// names found so far are returned with complete false, so a caller can say the
// list may be short. These are spelling matches only; a name that resembles the
// query is not evidence it is the one wanted.
func (r *Registry) NearNames(ctx context.Context, runID int64, name string, limit int, deadline time.Duration) (names []string, complete bool, err error) {
	if limit <= 0 {
		limit = 5
	}
	if deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, deadline)
		defer cancel()
	}
	hits, ferr := r.FuzzySymbols(ctx, runID, name, "", limit*3)
	if ferr != nil {
		if ctx.Err() != nil {
			return nil, false, nil
		}
		return nil, false, ferr
	}
	seen := map[string]bool{}
	for _, h := range hits {
		if h.Score < SuggestionMinScore || seen[h.Name] || h.Name == name {
			continue
		}
		seen[h.Name] = true
		names = append(names, h.Name)
		if len(names) == limit {
			break
		}
	}
	return names, ctx.Err() == nil, nil
}

// likeEscape escapes the characters a LIKE pattern gives a meaning to.
func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
