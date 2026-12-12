package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/enrich"
)

// unseenClause says why an empty relationship answer may be empty because of
// the index rather than the code: a pass that has not finished, an index
// behind HEAD, or files it did not parse. lead opens the answer INCOMPLETE
// with it, so a zero is never handed over bare while the index is blind to
// part of the repository.
//
// It is said of EMPTY answers only. Rows the index does hold are graded by
// their own evidence (the pending, stale and capture clauses name the files of
// an answer that are mid-update or changed); an empty answer has no files to
// name, and every unfinished part of the index could be where its rows are.
//
// It is not stacked on an answer that already opens UNKNOWN, UNRELIABLE or
// UNVERIFIED: those already say not to act on it.
func (s *Server) unseenClause(ctx context.Context, r *Response) string {
	if s.at != nil || r.IndexRevision == 0 || len(r.Items) > 0 || r.Reliability == nil {
		return ""
	}
	if lvl := r.Reliability.Level; lvl != ReliabilityGood && lvl != ReliabilityIncomplete {
		return ""
	}
	var parts []string
	if root := s.deps.Config.RepoRoot; root != "" {
		if st, ok := enrich.Load(filepath.Join(root, ".graphlume")); ok && st.Running() {
			done, total := st.Done()
			parts = append(parts, fmt.Sprintf("compiler indexers are still running in the background (%d of %d done), "+
				"so what they prove is not listed yet", done, total))
		}
	}
	if s.deps.Registry != nil {
		f := s.factsFor(ctx, r.IndexRevision)
		if f.pendingErr == nil && f.pendingN > 0 {
			parts = append(parts, fmt.Sprintf("an update of the index is part way through (%d changed file(s) not applied yet)", f.pendingN))
		}
		if f.queueLoaded && (f.queue.Files > 0 || f.queue.TypesOwed) {
			parts = append(parts, fmt.Sprintf("resolution has not finished (%d file(s) still queued)", f.queue.Files))
		}
	}
	if p := r.Provenance; p != nil && (p.Freshness == FreshnessBehind || p.Freshness == FreshnessDiverged) {
		if p.BuiltAtSHA != "" && p.HeadSHA != "" && p.BuiltAtSHA != p.HeadSHA {
			parts = append(parts, fmt.Sprintf("the index was built from %s and HEAD is now %s, so later changes are not in it",
				shortSHA(p.BuiltAtSHA), shortSHA(p.HeadSHA)))
		} else {
			parts = append(parts, "the index is behind the working tree, so recent changes are not in it")
		}
	}
	if s.deps.Registry != nil {
		if sum, err := s.deps.Registry.ParseSummary(ctx, r.IndexRevision); err == nil {
			if n := sum.TooLarge + sum.Incomplete; n > 0 {
				example := ""
				switch {
				case len(sum.LargestTooLarge) > 0:
					example = ", such as " + sum.LargestTooLarge[0].Path
				case len(sum.IncompleteFiles) > 0:
					example = ", such as " + sum.IncompleteFiles[0].Path
				}
				parts = append(parts, fmt.Sprintf("%d file(s) were not parsed (over the size limit or stopped by a parse limit%s), "+
					"so what they call is not seen", n, example))
			}
		}
	}
	return strings.Join(parts, "; ")
}
