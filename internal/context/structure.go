package context

import (
	"context"
	"slices"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/search"
)

// The structural facts the fusion sites hand search.StructuralMultiplier.
// Each one is read from the index (exported, a resolved inbound edge, an
// explicit deprecation marker in the stored text, the path) or given by the
// caller (the working diff). A fact that cannot be read is left false, which
// is neutral: it withholds a boost or a penalty, and never penalises.

// inboundSource is the optional read of how many resolved edges point at each
// symbol. It is optional so a fake Registry need not grow a method: one
// without it gives no candidate the used-export boost.
type inboundSource interface {
	IncomingEdgeCounts(ctx context.Context, runID int64, ids []int64) (map[int64]int, error)
}

// symbolStructures returns the structural facts of each id the catalogue
// holds. near is the working diff (Request.WorkingDiff).
//
// It reads one grouped edge count for the whole set and, per file, the
// stored text up to the last header it needs. A file whose text the index
// does not hold has no readable marker, so nothing in it is marked
// deprecated. The note is non-empty when the edge counts could not be read.
func symbolStructures(ctx context.Context, reg Registry, runID int64, cat *catalogue,
	ids []int64, near map[int64]bool) (map[int64]search.Structure, string) {
	out := make(map[int64]search.Structure, len(ids))
	known := make([]int64, 0, len(ids))
	lastLine := map[string]int{}
	for _, id := range ids {
		sym, ok := cat.symbols[id]
		if _, seen := out[id]; !ok || seen {
			continue
		}
		p := cat.path(id)
		st := search.PathStructure(p)
		st.InWorkingDiff = near[id]
		st.Exported = sym.Exported
		out[id] = st
		known = append(known, id)
		lastLine[p] = max(lastLine[p], sym.Range.Start.Line+search.MaxHeaderLines)
	}
	slices.Sort(known)

	note := ""
	if src, ok := reg.(inboundSource); ok && len(known) > 0 {
		counts, err := src.IncomingEdgeCounts(ctx, runID, known)
		if err != nil {
			note = "Resolved inbound edges were not read (" + err.Error() + "), so no semantic seed was " +
				"ranked up for being an exported definition something uses."
		}
		for id, n := range counts {
			if st, ok := out[id]; ok && n > 0 {
				st.ResolvedInbound = true
				out[id] = st
			}
		}
	}

	text := make(map[string][]string, len(lastLine))
	for _, id := range known {
		p := cat.path(id)
		lines, read := text[p]
		if !read {
			if excerpt, err := reg.FileExcerpt(ctx, runID, p, 1, lastLine[p]); err == nil {
				lines = strings.Split(excerpt, "\n")
			}
			text[p] = lines
		}
		if search.DeprecationMarker(lines, cat.symbols[id].Range.Start.Line-1) {
			st := out[id]
			st.Deprecated = true
			out[id] = st
		}
	}
	return out, note
}

// semanticIDs are the symbols semantic search found, in rank order.
func semanticIDs(hits []SemanticHit) []int64 {
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.SymbolID
	}
	return ids
}

// nearSet is the working diff as a set, and the files that hold it.
func nearSet(cat *catalogue, ids []int64) (symbols, files map[int64]bool) {
	if len(ids) == 0 {
		return nil, nil
	}
	symbols = make(map[int64]bool, len(ids))
	files = make(map[int64]bool, len(ids))
	for _, id := range ids {
		symbols[id] = true
		if sym, ok := cat.symbols[id]; ok {
			files[sym.FileID] = true
		}
	}
	return symbols, files
}
