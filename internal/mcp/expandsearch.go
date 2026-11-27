package mcp

import (
	"context"
	"fmt"
	"strings"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// File search fused across its ranked lists: the query's full text, the
// files semantic hits fall in, and the files the caller's expand terms find.
// Every list is a way of finding a file; none is a relationship, so no
// result carries a confidence.

// semFile is one file's best semantic hit: its place in the semantic list of
// files and the symbol that put it there.
type semFile struct {
	rank int
	sym  registry.SymbolHit
}

// fileLists are the ranked lists one file search fuses.
type fileLists struct {
	query     string
	semantic  bool
	lexical   []registry.FileMatch
	meaning   map[string]semFile
	expansion []devctx.ExpansionMatch
	// near are the files holding part of the working-tree diff
	// (workingDiff): each gets the structural multiplier's working-diff
	// boost. Nil is no diff.
	near map[string]bool
}

// ExpandedFile is one file of a search the expand terms took part in.
type ExpandedFile struct {
	Path string `json:"path"`
	// Why says which lists found the file.
	Why string `json:"why"`
	// DiscoveryMode is set when the query's own text did not match the
	// file: semantic_seed when meaning found it, agent_expansion when only
	// the expand terms did.
	DiscoveryMode string `json:"discovery_mode,omitempty"`
	// ExpandTerms are the expand terms the file matched.
	ExpandTerms []string `json:"expand_terms,omitempty"`

	sym      *registry.SymbolHit
	expanded bool
}

// fuse ranks the files of every list by weighted RRF. A file only the expand
// terms found is kept only when it holds enough of them to be admitted on its
// own (devctx.TextAdmits): a file one guessed word finds is not a result.
func (l fileLists) fuse() []ExpandedFile {
	minTerms := devctx.DefaultTuning().MinLexicalTerms
	type entry struct {
		cand  *search.Candidate
		terms []string
	}
	byPath := map[string]*entry{}
	var order []*entry
	entryFor := func(path string) *entry {
		e := byPath[path]
		if e == nil {
			st := search.PathStructure(path)
			st.InWorkingDiff = l.near[path]
			e = &entry{cand: &search.Candidate{ID: int64(len(order) + 1), Path: path, Ranks: map[search.Signal]int{},
				Beta: search.StructuralMultiplier(st)}}
			byPath[path] = e
			order = append(order, e)
		}
		return e
	}
	for i, m := range l.lexical {
		entryFor(m.Path).cand.Ranks[search.SignalLexical] = i + 1
	}
	// The semantic files in rank order, so the ids above stay assigned in
	// an order fixed by the lists rather than by map iteration.
	sem := make([]string, len(l.meaning))
	for p, f := range l.meaning {
		sem[f.rank-1] = p
	}
	for _, p := range sem {
		f := l.meaning[p]
		c := entryFor(p).cand
		c.Ranks[search.SignalSemantic] = f.rank
		c.ExactName = search.ExactName(l.query, f.sym.Name)
	}
	for _, m := range l.expansion {
		_, found := byPath[m.Path]
		if !found && !devctx.TextAdmits(0, len(m.Terms), false, minTerms) {
			continue
		}
		e := entryFor(m.Path)
		e.cand.Ranks[search.SignalAgentExpansion] = m.Rank
		e.terms = m.Terms
	}

	flat := make([]search.Candidate, len(order))
	for i, e := range order {
		flat[i] = *e.cand
	}
	out := make([]ExpandedFile, 0, len(order))
	for _, f := range search.Fuse(flat, search.WeightsFor(search.QueryShape(l.query), l.semantic)) {
		e := order[f.ID-1]
		r := ExpandedFile{Path: e.cand.Path, ExpandTerms: e.terms, expanded: len(e.terms) > 0}
		_, lexical := f.SignalRanks[search.SignalLexical]
		sf, semantic := l.meaning[r.Path]
		var why []string
		switch {
		case lexical:
			why = append(why, "full-text match")
			if semantic {
				why = append(why, fmt.Sprintf("also near the query by meaning (%s)", sf.sym.Name))
			}
		case semantic:
			why = append(why, fmt.Sprintf("near the query by meaning only (%s); no full-text match, a lead to verify", sf.sym.Name))
			r.DiscoveryMode = devctx.DiscoveryModeSemanticSeed
		default:
			why = append(why, "found by the expand terms only, the caller's guesses at names in the code; "+
				"no full-text match, a lead to verify")
			r.DiscoveryMode = devctx.DiscoveryModeAgentExpansion
		}
		if r.expanded {
			why = append(why, "matches the expand "+expandNoun(len(e.terms))+" "+quotedTerms(e.terms))
		}
		r.Why = strings.Join(why, "; ")
		if semantic {
			s := sf.sym
			r.sym = &s
		}
		out = append(out, r)
	}
	return out
}

// item is the search tool's row for the file.
func (f ExpandedFile) item() Item {
	it := Item{Kind: "file", Path: f.Path, Why: f.Why, DiscoveryMode: f.DiscoveryMode}
	if f.sym != nil {
		it.Name, it.Line = f.sym.Name, f.sym.StartLine
	}
	return it
}

// SearchExpanded is the lexical search fused with the caller's expand terms:
// the files match finds and the files the terms find, best first, at most
// limit of them, and whether more were found. expand are
// devctx.ValidateExpand's output, and near the files holding part of the
// working-tree diff (nil for none). The command line and the search tool
// share it, so both answer the same question the same way.
func SearchExpanded(ctx context.Context, reg devctx.FileSearcher, query, match string, expand []string,
	near map[string]bool, limit int) ([]ExpandedFile, bool, error) {
	lexical, err := reg.SearchFiles(ctx, match, searchFanIn)
	if err != nil {
		return nil, false, err
	}
	exp, err := devctx.SearchExpansion(ctx, reg, expand, searchFanIn)
	if err != nil {
		return nil, false, err
	}
	files := fileLists{query: query, lexical: lexical, expansion: exp, near: near}.fuse()
	more := len(files) > limit
	if more {
		files = files[:limit]
	}
	return files, more, nil
}

func expandNoun(n int) string {
	if n == 1 {
		return "term"
	}
	return "terms"
}

// quotedTerms renders terms as "a", "b" and "c".
func quotedTerms(terms []string) string {
	q := make([]string, len(terms))
	for i, t := range terms {
		q[i] = fmt.Sprintf("%q", t)
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}
