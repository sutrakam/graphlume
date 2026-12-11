package mcp

import (
	"context"
	"fmt"
	"path/filepath"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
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
// files, with the files the expand terms find as a third list). An error
// wrapping devctx.ErrSemanticUnavailable means the caller falls back to
// lexical.
//
// A result found only by meaning is tagged discovery_mode=semantic_seed and
// carries no confidence: similarity is a lead, not a relationship.
func (s *Server) searchByMeaning(ctx context.Context, runID int64, status, mode, query, match string,
	limit int, rewritten, expand []string, win searchWindow) (*Response, error) {
	fan := win.fetch(limit)
	if mode == searchHybrid {
		fan = max(fan, searchFanIn)
	}
	// Hybrid, like context packs, ranks code only; mode semantic, which a
	// caller asks for by name, ranks test files' symbols too.
	searcher := s.deps.Semantic
	if ti, ok := searcher.(devctx.TestInclusiveSearcher); ok && mode == searchSemantic {
		searcher = ti.IncludingTests()
	}
	hits, err := searcher.SemanticSearch(ctx, runID, query, fan)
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
		var more bool
		resp.Items, more = pageWindow(filterWindow(ctx, s, runID, win, resp.Items, func(it Item) string { return it.Path }),
			win.offset, limit)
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

	// Hybrid: files. The bm25 list, each file's best semantic hit, and the
	// files the expand terms find.
	matches, err := s.deps.Registry.SearchFiles(ctx, match, searchFanIn)
	if err != nil {
		return nil, err
	}
	var exp []devctx.ExpansionMatch
	if len(expand) > 0 {
		if exp, err = devctx.SearchExpansion(ctx, s.deps.Registry, expand, searchFanIn); err != nil {
			return nil, err
		}
	}
	meaning := map[string]semFile{}
	for _, h := range hits {
		sym, ok := syms[h.SymbolID]
		if !ok {
			continue
		}
		if _, seen := meaning[sym.FilePath]; seen {
			continue
		}
		meaning[sym.FilePath] = semFile{rank: len(meaning) + 1, sym: sym}
	}
	files := fileLists{query: query, semantic: true, lexical: matches, meaning: meaning, expansion: exp,
		near: s.workingDiff(ctx, runID).files}.fuse()
	files, more := pageWindow(filterWindow(ctx, s, runID, win, files, func(f ExpandedFile) string { return f.Path }),
		win.offset, limit)
	for _, f := range files {
		resp.Items = append(resp.Items, f.item())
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

// pendingEmbeddingJob returns the embedding job's progress when it is
// unfinished and for revision runID.
func (s *Server) pendingEmbeddingJob(runID int64) (semantic.JobProgress, bool) {
	if s.deps.MetaDir == "" {
		return semantic.JobProgress{}, false
	}
	p, ok := semantic.ReadJob(filepath.Join(s.deps.MetaDir, semantic.JobFile))
	if !ok || p.Finished() || p.RunID != runID {
		return semantic.JobProgress{}, false
	}
	return p, true
}

// embeddingJobNote is the note a search answered by meaning carries while
// the embedding job (semantic.JobFile in the index directory) has not
// finished: the graph was published first, and meaning reaches only the
// symbols embedded so far. Empty when there is no job, it is done, or it is
// of another revision than runID (see pendingEmbeddingJob). It
// says how far the vectors are, not that a job is running: one that died
// is finished by `graphlume semantic embed`. A search that fell back to
// text does not carry it.
func (s *Server) embeddingJobNote(runID int64) string {
	p, ok := s.pendingEmbeddingJob(runID)
	if !ok {
		return ""
	}
	return embeddingProgressNote(p, "results by meaning cover only the symbols embedded so far",
		"`graphlume semantic embed` finishes one that stopped")
}

// embeddingProgressNote is the one wording of an unfinished embedding job's
// progress: what that means for this answer (effect), then where the job is
// shown, then any further hint.
func embeddingProgressNote(p semantic.JobProgress, effect, hint string) string {
	tail := "`graphlume semantic status` shows the job"
	if hint != "" {
		tail += "; " + hint
	}
	return fmt.Sprintf("degraded: embeddings %d%% done; %s (%s).", p.Percent(), effect, tail)
}
