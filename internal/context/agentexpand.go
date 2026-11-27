package context

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// Agent query expansion: the expand parameter.
//
// The calling agent's model already knows that "charge the card" is likely
// spelled capture, payment, billing or settle in code. It passes those guesses
// as expand terms, and GraphLume searches for them as one more lexical signal,
// with no model, no network and no consent step of its own.
//
// An expand term is the CALLER'S GUESS, not the user's words, so it counts for
// less: a half task term in admission, ExpansionShare of the lexical weight in
// fusion, and a unit only the guesses admit is tagged
// discovery_mode=agent_expansion and carries no confidence. A guess is a way
// of finding code, never a relationship.

// DiscoveryModeAgentExpansion tags an item whose admission needed the
// caller's expand terms.
const DiscoveryModeAgentExpansion = "agent_expansion"

// MaxExpandTerms is the most expand terms one request searches for.
const MaxExpandTerms = 12

// The length bounds of one expand term, in characters.
const (
	minExpandRunes = 2
	maxExpandRunes = 64
)

// expandTerm is one validated expand term: what the caller wrote, and the
// words it is searched as.
type expandTerm struct {
	text  string
	parts []string
}

// ftsOperators are the words FTS5 reads as syntax. A term that is one of them
// is a mistake or an attempt to change the query, and is dropped either way.
var ftsOperators = map[string]bool{"AND": true, "OR": true, "NOT": true, "NEAR": true}

// ValidateExpand returns the expand terms that will be searched for, sorted,
// and a note saying what was dropped and why. Nothing is a failure: a bad term
// is dropped and counted.
//
// A term is kept when it is 2 to 64 identifier characters (letters, digits
// and _ . - /), is not an FTS operator, is not a word the query already
// holds, leaves a searchable word once split into its identifier parts with
// the stop words removed, and is not a respelling of a term already kept
// (capturePayment and capture_payment are one search). Terms are taken in the
// order given until MaxExpandTerms are kept; the rest are dropped.
func ValidateExpand(query string, terms []string) (kept []string, notes []string) {
	parsed, notes := parseExpand(query, terms)
	for _, t := range parsed {
		kept = append(kept, t.text)
	}
	return kept, notes
}

// parseExpand is ValidateExpand with each kept term's search words.
func parseExpand(query string, terms []string) ([]expandTerm, []string) {
	if len(terms) == 0 {
		return nil, nil
	}
	inQuery := map[string]bool{}
	for _, f := range strings.Fields(query) {
		inQuery[strings.ToLower(f)] = true
	}
	for _, f := range fields(query) {
		inQuery[strings.ToLower(f)] = true
	}

	var overCap, badShape, operator, repeated, stopOnly int
	byKey := map[string]int{}
	var out []expandTerm
	for _, raw := range terms {
		t := strings.TrimSpace(raw)
		switch {
		case !identifierShaped(t):
			badShape++
			continue
		case ftsOperators[strings.ToUpper(t)]:
			operator++
			continue
		}
		parts := expandParts(t)
		switch {
		case len(parts) == 0:
			stopOnly++
			continue
		case inQuery[strings.ToLower(t)] || inQuery[strings.Join(parts, "")]:
			repeated++
			continue
		}
		key := strings.Join(parts, " ")
		if i, dup := byKey[key]; dup {
			// The smaller spelling wins, so which one is shown does not
			// depend on the order the caller listed them in.
			if t < out[i].text {
				out[i].text = t
			}
			repeated++
			continue
		}
		if len(out) == MaxExpandTerms {
			overCap++
			continue
		}
		byKey[key] = len(out)
		out = append(out, expandTerm{text: t, parts: parts})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].text < out[j].text })

	var why []string
	add := func(n int, reason string) {
		if n > 0 {
			why = append(why, fmt.Sprintf("%d %s", n, reason))
		}
	}
	add(overCap, fmt.Sprintf("over the limit of %d", MaxExpandTerms))
	add(badShape, "not 2 to 64 identifier characters (letters, digits, _ . - /)")
	add(operator, "search operators (AND, OR, NOT, NEAR)")
	add(repeated, "repeated or already in the query")
	add(stopOnly, "stop words only")
	if len(why) == 0 {
		return out, nil
	}
	dropped := overCap + badShape + operator + repeated + stopOnly
	return out, []string{fmt.Sprintf("Ignored %d of %d expand terms: %s.", dropped, len(terms), strings.Join(why, "; "))}
}

// identifierShaped reports whether t is 2 to 64 characters of letters,
// digits, underscores, dots, hyphens and slashes.
func identifierShaped(t string) bool {
	if n := utf8.RuneCountInString(t); n < minExpandRunes || n > maxExpandRunes || !utf8.ValidString(t) {
		return false
	}
	for _, r := range t {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' && r != '-' && r != '/' {
			return false
		}
	}
	return true
}

// expandParts is what a term is searched as: its identifier parts, stop words
// removed, each reduced to the characters an FTS query may hold.
func expandParts(t string) []string {
	var parts []string
	for _, p := range search.SplitIdentifier(t) {
		if stopwords[p] {
			continue
		}
		if clean := sanitiseFTS(p); clean != "" && !contains(parts, clean) {
			parts = append(parts, clean)
		}
	}
	return parts
}

// queries are the FTS expressions one term is searched with. A one-word term
// is the word and its stem, as a task term is (queryForms). A term of
// several words is the identifier written as one token (capturePayment is
// stored as the single token capturepayment) or all of its words anywhere in
// the file (capture_payment is stored as two). Every word is reduced to
// [a-z0-9_] and quoted, and AND is the only operator written, so no caller
// text reaches the FTS parser as syntax.
func (e expandTerm) queries() []string {
	if len(e.parts) == 1 {
		return queryForms(Term{Text: e.parts[0], Stem: stem(e.parts[0])})
	}
	quoted := make([]string, len(e.parts))
	for i, p := range e.parts {
		quoted[i] = `"` + p + `"`
	}
	return []string{`"` + strings.Join(e.parts, "") + `"`, strings.Join(quoted, " AND ")}
}

// FileSearcher is the full-text search an expansion runs against;
// *registry.Registry implements it.
type FileSearcher interface {
	SearchFiles(ctx context.Context, query string, limit int) ([]registry.FileMatch, error)
}

// ExpansionMatch is one file the expand terms found.
type ExpansionMatch struct {
	FileID int64
	Path   string
	// Terms are the expand terms the file matched, sorted.
	Terms []string
	// Rank is the file's 1-based place in the expansion list: most terms
	// first, then the best place any one term's query gave it, then path.
	Rank int

	best int
}

// SearchExpansion runs each expand term's queries, at most limit files each,
// and returns the files they matched, ranked. terms are ValidateExpand's
// output; a term that does not validate is not searched.
func SearchExpansion(ctx context.Context, reg FileSearcher, terms []string, limit int) ([]ExpansionMatch, error) {
	parsed, _ := parseExpand("", terms)
	return searchExpansion(ctx, reg, parsed, limit)
}

func searchExpansion(ctx context.Context, reg FileSearcher, terms []expandTerm, limit int) ([]ExpansionMatch, error) {
	byFile := map[int64]*ExpansionMatch{}
	for _, t := range terms {
		for _, q := range t.queries() {
			matches, err := reg.SearchFiles(ctx, q, limit)
			if err != nil {
				return nil, fmt.Errorf("expand term %q: %w", t.text, err)
			}
			for i, m := range matches {
				e := byFile[m.FileID]
				if e == nil {
					e = &ExpansionMatch{FileID: m.FileID, Path: m.Path, best: i + 1}
					byFile[m.FileID] = e
				}
				if !contains(e.Terms, t.text) {
					e.Terms = append(e.Terms, t.text)
				}
				e.best = min(e.best, i+1)
			}
		}
	}
	out := make([]ExpansionMatch, 0, len(byFile))
	for _, e := range byFile {
		sort.Strings(e.Terms)
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case len(a.Terms) != len(b.Terms):
			return len(a.Terms) > len(b.Terms)
		case a.best != b.best:
			return a.best < b.best
		case a.Path != b.Path:
			return a.Path < b.Path
		}
		return a.FileID < b.FileID
	})
	for i := range out {
		out[i].Rank = i + 1
	}
	return out, nil
}

// TextAdmits is the admission rule for text evidence, counted in distinct
// terms: userTerms of the task's own words, expandTerms of the caller's
// guesses, and a semantic hit counting as one task term. It admits min task
// terms; or min counting each expand term as half a task term; or min expand
// terms on their own. So one task word and one guess (a word in a comment and
// a lucky guess) is not enough, one task word and two guesses is, and a file
// only the guesses found needs two of them.
func TextAdmits(userTerms, expandTerms int, semantic bool, min int) bool {
	whole := userTerms
	if semantic {
		whole++
	}
	return 2*whole+expandTerms >= 2*min || (expandTerms > 0 && expandTerms >= min)
}

// expansionHits runs the pack's expand terms and keys what they found by file.
func expansionHits(ctx context.Context, reg FileSearcher, terms []expandTerm, th Thresholds) (map[int64]*ExpansionMatch, error) {
	matches, err := searchExpansion(ctx, reg, terms, th.LexicalLimit)
	if err != nil {
		return nil, err
	}
	hits := make(map[int64]*ExpansionMatch, len(matches))
	for i := range matches {
		hits[matches[i].FileID] = &matches[i]
	}
	return hits, nil
}

// expansionNote tells the caller what its expand terms did, once.
func expansionNote(terms []expandTerm, hits map[int64]*ExpansionMatch) string {
	shown := make([]string, len(terms))
	for i, t := range terms {
		shown[i] = t.text
	}
	return fmt.Sprintf("Also searched the expand %s %s, the caller's guesses at names in the code: %s matched. "+
		"Each counts as half a task term, and an item only they admit is tagged discovery_mode=%s and carries no confidence.",
		termNoun(len(terms)), quoteList(shown), plural(len(hits), "file"), DiscoveryModeAgentExpansion)
}

// termNoun is "term" or "terms" for n of them.
func termNoun(n int) string {
	if n == 1 {
		return "term"
	}
	return "terms"
}

// expansionNameTerms are the expand terms as name terms, for choosing which
// unit of an expansion-led file roots the walk: the term written as one
// identifier, and each of its words.
func expansionNameTerms(terms []expandTerm) []Term {
	var out []Term
	seen := map[string]bool{}
	add := func(w string) {
		if !seen[w] {
			seen[w] = true
			out = append(out, Term{Text: w, Weight: weightNoun, Stem: stem(w)})
		}
	}
	for _, t := range terms {
		add(strings.Join(t.parts, ""))
		for _, p := range t.parts {
			add(p)
		}
	}
	return out
}

// addExpansionSeeds lets files that only the expand terms admit root the
// graph walk, as addSemanticSeeds does for semantic hits.
//
// A file the task's own words already corroborate was seeded by
// addLexicalSeeds; this takes the files that admit only once the expand terms
// are counted (TextAdmits), so a single guessed word never seeds anything. They
// are ordered by weighted RRF of their expansion rank and their task-word
// rank, a vendored or generated path penalised and a file holding part of the
// working diff (nearFiles) boosted, and at most
// th.ExpansionSeeds of them, one unit each, are added on top of MaxSeeds.
// With no expand terms the seed set is unchanged.
func addExpansionSeeds(cat *catalogue, task string, in Intent, terms []expandTerm, seeds []seed,
	lexical map[int64]*lexicalHit, hits map[int64]*ExpansionMatch, nearFiles map[int64]bool, th Thresholds) []seed {
	if th.ExpansionSeeds <= 0 || len(hits) == 0 {
		return seeds
	}
	seen := make(map[int64]bool, len(seeds))
	units := make(map[int64]bool, len(seeds))
	for _, s := range seeds {
		seen[s.symbolID] = true
		units[cat.unit(s.symbolID)] = true
	}

	files := make([]*lexicalHit, 0, len(lexical))
	for _, h := range lexical {
		files = append(files, h)
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].weight != files[j].weight {
			return files[i].weight > files[j].weight
		}
		return files[i].fileID < files[j].fileID
	})
	fileRank := make(map[int64]int, len(files))
	for i, h := range files {
		fileRank[h.fileID] = i + 1
	}

	var cands []search.Candidate
	for fileID, e := range hits {
		user := 0
		if h := lexical[fileID]; h != nil {
			user = len(h.terms)
		}
		if TextAdmits(user, 0, false, th.MinLexicalTerms) || !TextAdmits(user, len(e.Terms), false, th.MinLexicalTerms) {
			continue
		}
		ranks := map[search.Signal]int{search.SignalAgentExpansion: e.Rank}
		if r := fileRank[fileID]; r > 0 {
			ranks[search.SignalLexical] = r
		}
		st := search.PathStructure(e.Path)
		st.InWorkingDiff = nearFiles[fileID]
		cands = append(cands, search.Candidate{
			ID: fileID, Ranks: ranks, Path: e.Path,
			Beta: search.StructuralMultiplier(st),
		})
	}
	if len(cands) == 0 {
		return seeds
	}

	// Semantic search plays no part here, and the expansion weight is the
	// same share of the lexical one for every shape, so the order is the
	// same whether or not it is on.
	nameTerms := append(expansionNameTerms(terms), in.Terms...)
	added := 0
	for _, f := range search.Fuse(cands, search.WeightsFor(search.QueryShape(task), false)) {
		if added >= th.ExpansionSeeds {
			break
		}
		var best int64
		var bestScore float64
		for _, id := range cat.unitsByFile[f.ID] {
			if seen[id] || units[cat.unit(id)] || cat.isDocUnit(id) || cat.isTestUnit(id) {
				continue
			}
			score, _ := nameSignal(cat.symbols[id].Name, nameTerms)
			if best == 0 || score > bestScore || (score == bestScore && id < best) {
				best, bestScore = id, score
			}
		}
		if best == 0 {
			continue
		}
		seen[best], units[cat.unit(best)] = true, true
		seeds = append(seeds, seed{symbolID: best, score: th.SeedName, matched: hits[f.ID].Terms, fromExpansion: true})
		added++
	}
	return seeds
}

// fromExpansion records the expand-term evidence of each matched file on its
// units: the terms it matched and a signal in (0,1], the share of the expand
// terms matched scaled by the file's place in the expansion list. A file with
// no units becomes a file candidate, as a text match does.
func (b *builder) fromExpansion(hits map[int64]*ExpansionMatch, terms int) {
	if len(hits) == 0 || terms == 0 {
		return
	}
	fileIDs := make([]int64, 0, len(hits))
	for id := range hits {
		fileIDs = append(fileIDs, id)
	}
	sort.Slice(fileIDs, func(i, j int) bool { return fileIDs[i] < fileIDs[j] })
	for _, fileID := range fileIDs {
		e := hits[fileID]
		strength := float64(search.RRFK) / float64(search.RRFK+e.Rank-1)
		score := float64(len(e.Terms)) / float64(terms) * (0.5 + 0.5*strength)
		units := b.cat.unitsByFile[fileID]
		for _, unitID := range units {
			c := b.unitFor(unitID)
			c.expansion, c.expTerms = score, e.Terms
		}
		if len(units) == 0 {
			// A file with no symbols, as in fromLexical.
			b.addFileCandidate(fileID, 0, nil)
			if c := b.units[syntheticFileBase-fileID]; c != nil {
				c.expansion, c.expTerms = score, e.Terms
			}
		}
	}
}

// groundExpansion adds the fast grounding path's expansion candidates: the
// files the caller's expand terms find, after the ones the prompt's own words
// found, each holding at least two of the terms (TextAdmits with no task
// term, since a file the prompt's words found is already a candidate). They
// are tagged discovery_mode=agent_expansion and carry no confidence. A lookup
// failure is noted on the spec, as the other lookups' are.
func groundExpansion(ctx context.Context, reg FileSearcher, spec *PromptSpec, opts PromptOptions, scope string, seen map[string]bool) {
	terms, _ := parseExpand(opts.RawPrompt, opts.Expand)
	if len(terms) == 0 || (len(spec.Symbols) >= maxGroundedSymbols && len(spec.Tests) >= maxGroundedSymbols) {
		return
	}
	matches, err := searchExpansion(ctx, reg, terms, fastExpansionLimit)
	if err != nil {
		spec.noteError(err)
		return
	}
	minTerms := DefaultTuning().MinLexicalTerms
	for _, m := range matches {
		if !TextAdmits(0, len(m.Terms), false, minTerms) {
			continue
		}
		cleanPath := sanitizePromptText(filepath.ToSlash(m.Path))
		if cleanPath == "" || !underScope(cleanPath, scope) {
			continue
		}
		if opts.RepoRoot != "" {
			if _, statErr := os.Stat(filepath.Join(opts.RepoRoot, filepath.FromSlash(cleanPath))); statErr != nil {
				continue
			}
		}
		if capability.IsTestPath(cleanPath) {
			if len(spec.Tests) < maxGroundedSymbols && !contains(spec.Tests, cleanPath) {
				spec.Tests = append(spec.Tests, cleanPath)
			}
			continue
		}
		key := fmt.Sprintf("%s:%s:%d", filepath.Base(cleanPath), cleanPath, 1)
		if len(spec.Symbols) >= maxGroundedSymbols || seen[key] {
			continue
		}
		seen[key] = true
		spec.Symbols = append(spec.Symbols, GroundedSymbol{
			Name:          filepath.Base(cleanPath),
			File:          cleanPath,
			StartLine:     1,
			DiscoveryMode: DiscoveryModeAgentExpansion,
		})
	}
}

// maxGroundedSymbols is how many candidates, and how many tests, grounding
// offers: the bound the fast path's other lookups keep.
const maxGroundedSymbols = 5

// fastExpansionLimit is how many files each expand-term query reads on the
// fast grounding path: the file search's own bound there.
const fastExpansionLimit = 8
