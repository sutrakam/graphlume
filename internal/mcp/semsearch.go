package mcp

import (
	"context"
	"fmt"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// semanticOffNote is what a caller that asked for meaning is told when the
// index has no semantic search. It names the human step: no tool can enable
// semantic search or fetch a model.
const semanticOffNote = "Semantic search is not enabled here, so this is a lexical search. " +
	"The user can enable it in a terminal with `graphlume semantic enable`; no tool can."

// searchMode resolves the requested mode against what the server has: the
// default is hybrid with semantic search and lexical without, and a request
// for meaning on a server without it is answered lexically, with a note.
func (s *Server) searchMode(requested string) (mode, note string) {
	on := s.deps.Semantic != nil
	switch {
	case requested == "" && on:
		return searchHybrid, ""
	case requested == "" || requested == searchLexical:
		return searchLexical, ""
	case !on:
		return searchLexical, semanticOffNote
	}
	return requested, ""
}

// searchFanIn is how many results each list contributes to hybrid fusion
// (search.MaxPerSignal).
const searchFanIn = search.MaxPerSignal

// searchByMeaning answers mode semantic (symbols by meaning) and hybrid
// (files, by weighted RRF of the bm25 list and the semantic list mapped to
// files). An error wrapping devctx.ErrSemanticUnavailable means the caller
// falls back to lexical.
//
// A result found only by meaning is tagged discovery_mode=semantic_seed and
// carries no confidence: similarity is a lead, not a relationship.
func (s *Server) searchByMeaning(ctx context.Context, runID int64, status, mode, query, match string,
	limit int, rewritten []string) (*Response, error) {
	fan := limit + 1
	if mode == searchHybrid {
		fan = max(fan, searchFanIn)
	}
	hits, err := s.deps.Semantic.SemanticSearch(ctx, runID, query, fan)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.SymbolID
	}
	syms, err := s.deps.Registry.SymbolsByIDs(ctx, runID, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", devctx.ErrSemanticUnavailable, err)
	}

	resp := &Response{IndexRevision: runID, IndexStatus: status, itemCap: limit}
	if mode == searchSemantic {
		for _, h := range hits {
			sym, ok := syms[h.SymbolID]
			if !ok {
				continue
			}
			resp.Items = append(resp.Items, Item{
				Kind: sym.Kind, Name: sym.Name, FQN: sym.FQN, Path: sym.FilePath, Line: sym.StartLine,
				Why:           fmt.Sprintf("semantic match #%d: near the query by meaning; a lead to verify, not a relationship", h.Rank),
				DiscoveryMode: devctx.DiscoveryModeSemanticSeed,
			})
		}
		more := len(resp.Items) > limit
		if more {
			resp.Items = resp.Items[:limit]
		}
		resp.Summary = fmt.Sprintf("%d symbol(s) near %q by meaning.", len(resp.Items), query)
		if more {
			resp.Summary = fmt.Sprintf("The %d symbol(s) nearest %q by meaning; more are near.", len(resp.Items), query)
			resp.markTruncated(fmt.Sprintf("showing the %d nearest symbols; raise limit (maximum %d) for more", len(resp.Items), s.maxPage()))
		}
		if len(resp.Items) == 0 {
			resp.Notes = append(resp.Notes, "No symbol is near this query by meaning. Try mode lexical, or other words.")
		}
		return resp, nil
	}

	// Hybrid: files. The bm25 list, and each file's best semantic hit.
	matches, err := s.deps.Registry.SearchFiles(ctx, match, searchFanIn)
	if err != nil {
		return nil, err
	}
	type semFile struct {
		rank int
		sym  registry.SymbolHit
	}
	byPath := map[string]*search.Candidate{}
	semOf := map[string]semFile{}
	var cands []*search.Candidate
	candFor := func(path string) *search.Candidate {
		c := byPath[path]
		if c == nil {
			c = &search.Candidate{ID: int64(len(cands) + 1), Path: path, Ranks: map[search.Signal]int{},
				Beta: search.StructuralMultiplier(search.PathStructure(path))}
			byPath[path] = c
			cands = append(cands, c)
		}
		return c
	}
	for i, m := range matches {
		candFor(m.Path).Ranks[search.SignalLexical] = i + 1
	}
	fileRank := 0
	for _, h := range hits {
		sym, ok := syms[h.SymbolID]
		if !ok {
			continue
		}
		if _, seen := semOf[sym.FilePath]; seen {
			continue
		}
		fileRank++
		semOf[sym.FilePath] = semFile{rank: h.Rank, sym: sym}
		c := candFor(sym.FilePath)
		c.Ranks[search.SignalSemantic] = fileRank
		c.ExactName = search.ExactName(query, sym.Name)
	}
	// Candidate ids are assigned in first-seen order, which is fixed by the two
	// ranked lists; the path tie-break makes the output independent of it.
	flat := make([]search.Candidate, len(cands))
	for i, c := range cands {
		flat[i] = *c
	}
	fused := search.Fuse(flat, search.WeightsFor(search.QueryShape(query), true))
	pathOf := make(map[int64]string, len(cands))
	for _, c := range cands {
		pathOf[c.ID] = c.Path
	}
	more := len(fused) > limit
	if more {
		fused = fused[:limit]
	}
	for _, f := range fused {
		p := pathOf[f.ID]
		it := Item{Kind: "file", Path: p}
		_, lexical := f.SignalRanks[search.SignalLexical]
		sf, semantic := semOf[p]
		switch {
		case lexical && semantic:
			it.Why = fmt.Sprintf("full-text match; also near the query by meaning (%s)", sf.sym.Name)
		case semantic:
			it.Why = fmt.Sprintf("near the query by meaning only (%s); no full-text match, a lead to verify", sf.sym.Name)
			it.DiscoveryMode = devctx.DiscoveryModeSemanticSeed
		default:
			it.Why = "full-text match"
		}
		if semantic {
			it.Name, it.Line = sf.sym.Name, sf.sym.StartLine
		}
		resp.Items = append(resp.Items, it)
	}
	resp.Summary = fmt.Sprintf("%d file(s) matching %q by text or meaning.", len(resp.Items), query)
	if more {
		resp.Summary = fmt.Sprintf("The best %d file(s) matching %q by text or meaning; more match.", len(resp.Items), query)
		resp.markTruncated(fmt.Sprintf("showing the %d best files and more match; add a term to narrow it, "+
			"or raise limit (maximum %d)", len(resp.Items), s.maxPage()))
	}
	addRewrittenNote(resp, rewritten)
	if len(resp.Items) == 0 {
		resp.Notes = append(resp.Notes, "No file matches this query by text or by meaning. Try a shorter term.")
	}
	return resp, nil
}
