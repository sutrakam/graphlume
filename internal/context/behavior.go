package context

import (
	"context"
	"fmt"
	"maps"
	"math"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/search"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Behaviour search: "what checks a webhook's signature" answered from the
// index alone, with no embedding model.
//
// Full-text search asks for every word of a query in one file, which a
// sentence rarely gets. This ranks definitions instead, over text the index
// already holds for each (its name, doc comment and body, defs_fts): any of
// the query's words counts, in its other forms and with the concept lexicon's
// words for the same thing, and what the best matches call or are called by
// is one more list. The lists are fused by rank like every other search.

const (
	// behaviorDefinitions is how many of the ranked text matches are kept.
	behaviorDefinitions = 60
	// behaviorHop is how many of the best have their calls followed.
	behaviorHop = 16
	// behaviorMinLinks is how many of those a definition the text did not
	// match must be linked to: one link makes every helper a result.
	behaviorMinLinks = 2
	// behaviorMaxTerms bounds the words searched for.
	behaviorMaxTerms = 12
	// behaviorRead is how many text matches are read to be ranked.
	behaviorRead = 200
	// behaviorReadKept is how many are read when only some files count, so
	// that those of a small folder are among them.
	behaviorReadKept = 10000
	// behaviorLines is the length a definition is not marked down for.
	behaviorLines = 30
)

// BehaviorMatch is one definition a behaviour search found.
type BehaviorMatch struct {
	registry.SymbolHit
	// Words are the query's words, or the lexicon's, its text holds. Empty
	// for one found through calls alone.
	Words []string `json:"words,omitempty"`
	// Links is how many of the best text matches it calls or is called by.
	Links int `json:"links,omitempty"`
}

// Why says in one line why the definition is listed.
func (m BehaviorMatch) Why() string {
	link := ""
	if m.Links > 0 {
		link = fmt.Sprintf("linked by calls to %d of the best matches", m.Links)
	}
	if len(m.Words) == 0 {
		return link + "; its own text does not match, a lead to verify"
	}
	why := "its name, comment or body uses " + strings.Join(m.Words, ", ")
	if link != "" {
		why += "; " + link
	}
	return why
}

// WantsBehavior reports whether a query is a phrase in plain words, which a
// behaviour search can help, rather than a name or a snippet of code.
func WantsBehavior(query string) bool {
	if search.QueryShape(query) != search.ShapeNL || strings.ContainsAny(query, `"*`) {
		return false
	}
	for _, f := range strings.Fields(query) {
		if f == "AND" || f == "OR" || f == "NOT" {
			return false
		}
	}
	return true
}

// SearchBehavior ranks the run's definitions for a phrase in plain words, best
// first, at most limit of them. keep, when not nil, says which files count.
func SearchBehavior(ctx context.Context, reg *registry.Registry, runID int64, query string, limit int, keep func(path string) bool) ([]BehaviorMatch, error) {
	in := ParseTask(query)
	read := behaviorRead
	if keep != nil {
		read = behaviorReadKept
	}
	text, err := behaviorText(ctx, reg, in, read)
	if err != nil || len(text) == 0 {
		return nil, err
	}
	// Tests repeat the words of the code they test, so they count only when
	// the phrase asks for them.
	skipTests := !in.has("test")
	ids := make([]int64, 0, len(text))
	for _, h := range text {
		ids = append(ids, h.id)
	}
	syms, err := reg.SymbolsByIDs(ctx, runID, ids)
	if err != nil {
		return nil, fmt.Errorf("context: behaviour search: %w", err)
	}
	maps.DeleteFunc(syms, func(_ int64, s registry.SymbolHit) bool {
		return (keep != nil && !keep(s.FilePath)) || (skipTests && capability.IsTestPath(s.FilePath))
	})
	if len(text) > behaviorRead {
		// The best of the files that count, not those of them among the best.
		kept := text[:0]
		for _, h := range text {
			if _, ok := syms[h.id]; ok && len(kept) < behaviorRead {
				kept = append(kept, h)
			}
		}
		text = kept
	}
	text = rankText(text, syms, in)
	top := make([]int64, 0, behaviorHop)
	rankOf := map[int64]int{}
	for i, h := range text[:min(len(text), behaviorHop)] {
		top = append(top, h.id)
		rankOf[h.id] = i + 1
	}
	near, err := calledNear(ctx, reg, runID, top, rankOf)
	if err != nil {
		return nil, err
	}
	matched := make(map[int64]*textHit, len(text))
	ids = ids[:0]
	for _, h := range text {
		matched[h.id] = h
		ids = append(ids, h.id)
	}
	links := make(map[int64]callLinks, len(near))
	for _, n := range near {
		if matched[n.id] == nil {
			if n.count < behaviorMinLinks {
				continue
			}
			ids = append(ids, n.id)
		}
		links[n.id] = n
	}
	linked, err := reg.SymbolsByIDs(ctx, runID, ids[len(text):])
	if err != nil {
		return nil, fmt.Errorf("context: behaviour search: %w", err)
	}
	maps.Copy(syms, linked)

	cands := make([]search.Candidate, 0, len(syms))
	named := make([]search.Candidate, 0, len(syms))
	lexical, graph := 0, 0
	for _, id := range ids {
		s, ok := syms[id]
		if !ok || (keep != nil && !keep(s.FilePath)) || (skipTests && capability.IsTestPath(s.FilePath)) {
			continue
		}
		st := search.PathStructure(s.FilePath)
		c := search.Candidate{ID: id, Path: s.FilePath, Line: s.StartLine, Exported: s.Exported,
			Ranks: map[search.Signal]int{}, Beta: search.StructuralMultiplier(st)}
		if matched[id] != nil {
			lexical++
			c.Ranks[search.SignalLexical] = lexical
		}
		cands = append(cands, c)
		if nameWords(s.Name, in) > 0 {
			named = append(named, c)
		}
	}
	byID := make(map[int64]search.Candidate, len(cands))
	for _, c := range cands {
		byID[c.ID] = c
	}
	for _, n := range near {
		if c, ok := byID[n.id]; ok {
			graph++
			c.Ranks[search.SignalGraph] = graph
		}
	}
	sort.SliceStable(named, func(i, j int) bool {
		return nameWords(syms[named[i].ID].Name, in) > nameWords(syms[named[j].ID].Name, in)
	})
	for i, c := range named {
		c.Ranks[search.SignalName] = i + 1
	}

	var out []BehaviorMatch
	for _, f := range search.Fuse(cands, search.WeightsFor(search.ShapeNL, false)) {
		m := BehaviorMatch{SymbolHit: syms[f.ID], Links: links[f.ID].count}
		if h := matched[f.ID]; h != nil {
			m.Words = h.words
		}
		if out = append(out, m); len(out) == limit {
			break
		}
	}
	return out, nil
}

// wordForms is a word in the forms prose and code use it in: "storing" is also
// store, stores and stored. The index holds words as they were written.
func wordForms(word string) []string {
	word = sanitiseFTS(word)
	if word == "" {
		return nil
	}
	const minRoot = 4
	root := word
	for _, suffix := range []string{"ing", "ed", "es", "e", "s"} {
		if base, ok := strings.CutSuffix(word, suffix); ok && len(base) >= minRoot && (suffix != "s" || !strings.HasSuffix(base, "s")) {
			root = base
			break
		}
	}
	forms := []string{word}
	if len(root) < minRoot {
		return append(forms, word+"s")
	}
	for _, suffix := range []string{"", "e", "s", "es", "ed", "ing"} {
		if f := root + suffix; f != word {
			forms = append(forms, f)
		}
	}
	return forms
}

// textHit is a definition whose text holds enough of the phrase's words.
type textHit struct {
	id    int64
	words []string
	score float64
}

// behaviorText finds the definitions whose text holds the phrase's words, the
// rarest combinations first.
//
// bm25 over every row that holds any of the words costs tens of milliseconds,
// nearly all of it on rows that hold one common word. Reading which rows hold
// a word is cheap, so that is all the index is asked, and rankText orders them.
func behaviorText(ctx context.Context, reg *registry.Registry, in Intent, read int) ([]*textHit, error) {
	type word struct {
		text   string
		weight float64
	}
	var words []word
	sets := map[int64]uint32{}
	var found []int
	for _, t := range in.Terms[:min(len(in.Terms), behaviorMaxTerms)] {
		w, match := word{text: t.Text, weight: t.textWeight()}, ""
		if forms := wordForms(t.Text); len(forms) > 0 {
			match = `"` + strings.Join(forms, `" OR "`) + `"`
		}
		if match == "" {
			continue
		}
		ids, err := reg.DefinitionIDs(ctx, match)
		if err != nil {
			return nil, fmt.Errorf("context: behaviour search: %w", err)
		}
		for _, id := range ids {
			sets[id] |= 1 << len(words)
		}
		words = append(words, w)
		found = append(found, len(ids))
	}
	// A word counts for more the fewer definitions hold it.
	for i := range words {
		words[i].weight *= math.Log1p(float64(len(sets)) / float64(max(found[i], 1)))
	}
	type set struct {
		mask   uint32
		words  []string
		weight float64
	}
	seen := map[uint32]bool{}
	var ranked []set
	for _, mask := range sets {
		if seen[mask] {
			continue
		}
		seen[mask] = true
		s := set{mask: mask}
		for i, w := range words {
			if mask&(1<<i) != 0 {
				s.words, s.weight = append(s.words, w.text), s.weight+w.weight
			}
		}
		if in.behaves(s.words) {
			sort.Strings(s.words)
			ranked = append(ranked, s)
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].weight != ranked[j].weight {
			return ranked[i].weight > ranked[j].weight
		}
		return ranked[i].mask < ranked[j].mask
	})
	inSet := map[uint32][]int64{}
	for id, mask := range sets {
		inSet[mask] = append(inSet[mask], id)
	}
	var out []*textHit
	for _, s := range ranked {
		for _, id := range inSet[s.mask] {
			out = append(out, &textHit{id: id, words: s.words, score: s.weight})
		}
		if len(out) >= read {
			break
		}
	}
	// The set the reading stopped in is cut by id, not by map order.
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].id < out[j].id
	})
	return out[:min(len(out), read)], nil
}

// rankText orders the text matches by the words they hold, for more when the
// name holds them, and for less when the definition is long: a long body holds
// any word sooner or later. It keeps the best behaviorDefinitions.
func rankText(text []*textHit, syms map[int64]registry.SymbolHit, in Intent) []*textHit {
	out := make([]*textHit, 0, len(text))
	for _, h := range text {
		s, ok := syms[h.id]
		if !ok {
			continue
		}
		lines := float64(max(s.EndLine-s.StartLine+1, 1))
		h.score *= (1 + float64(nameWords(s.Name, in))/2) / (1 + math.Log1p(lines/behaviorLines)/4)
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].id < out[j].id
	})
	return out[:min(len(out), behaviorDefinitions)]
}

// callLinks is a definition one call from the best text matches.
type callLinks struct {
	id    int64
	count int
	score float64
}

// calledNear lists what the top matches call or are called by, the ones
// linked to the most and the best of them first.
func calledNear(ctx context.Context, reg *registry.Registry, runID int64, top []int64, rankOf map[int64]int) ([]callLinks, error) {
	from, err := reg.EdgesFrom(ctx, runID, top, model.EdgeCalls)
	if err != nil {
		return nil, fmt.Errorf("context: behaviour search: calls: %w", err)
	}
	into, err := reg.EdgesInto(ctx, runID, top, model.EdgeCalls)
	if err != nil {
		return nil, fmt.Errorf("context: behaviour search: callers: %w", err)
	}
	type link struct{ of, at int64 }
	seen := map[link]bool{}
	byID := map[int64]*callLinks{}
	add := func(of, at int64) {
		if of == at || seen[link{of, at}] {
			return
		}
		seen[link{of, at}] = true
		n := byID[of]
		if n == nil {
			n = &callLinks{id: of}
			byID[of] = n
		}
		n.count++
		n.score += 1 / float64(search.RRFK+rankOf[at])
	}
	for _, e := range from {
		add(e.DstID, e.SrcID)
	}
	for _, e := range into {
		add(e.SrcID, e.DstID)
	}
	out := make([]callLinks, 0, len(byID))
	for _, n := range byID {
		out = append(out, *n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].id < out[j].id
	})
	return out, nil
}

// nameWords is how many of the query's words the definition's name holds.
func nameWords(name string, in Intent) int {
	n := 0
	words := search.SplitIdentifier(name)
	for _, t := range in.Terms {
		for _, w := range words {
			if matchesTerm(strings.ToLower(w), t) > 0 {
				n++
				break
			}
		}
	}
	return n
}

// has reports whether the phrase holds a word, in any of its forms.
func (in Intent) has(word string) bool {
	for _, t := range in.Terms {
		if matchesTerm(word, t) > 0 {
			return true
		}
	}
	return false
}

// behaves reports whether a definition holding these words does enough of
// what the phrase says to be listed. One word of several is a coincidence,
// and so is one word with one of the lexicon's words for the same thing.
func (in Intent) behaves(words []string) bool {
	own, lexicon := 0, 0
	for _, w := range words {
		if contains(in.Lexicon, w) {
			lexicon++
		} else {
			own++
		}
	}
	if len(in.Terms)-len(in.Lexicon) < 2 {
		return own > 0
	}
	return own >= 2 || (own == 1 && lexicon >= 2)
}
