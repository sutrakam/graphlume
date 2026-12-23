package registry

import (
	"context"
	"fmt"
	"strings"
)

// DefinitionTotals returns how many definitions the run holds, and how many
// of them the files at paths hold. The synthetic callers of files are left
// out: resolve adds one to a file with code outside every definition and
// removes it again when it ends up with no edge, so their number moves with
// binding, not with what the files define. Paths the run does not hold count
// zero.
//
// An incremental pass reads both before it replaces any file and again when
// it has finished: what the files it did not change define is the difference,
// and it cannot shrink (pipeline's shrink guard, audit 2).
func (r *Registry) DefinitionTotals(ctx context.Context, runID int64, paths []string) (total, inPaths int, err error) {
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM symbols WHERE index_run_id = ? AND kind <> ?`, runID, FileCallerKind).Scan(&total); err != nil {
		return 0, 0, fmt.Errorf("registry: count definitions: %w", err)
	}
	for _, batch := range chunkStrings(paths, retractBatch) {
		ph := make([]string, len(batch))
		args := make([]any, 0, len(batch)+2)
		args = append(args, runID, FileCallerKind)
		for i, p := range batch {
			ph[i] = "?"
			args = append(args, p)
		}
		var n int
		//nolint:gosec // G202: only ? placeholders are joined; the paths are bound
		if err := r.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE f.index_run_id = ? AND s.kind <> ? AND f.path IN (`+strings.Join(ph, ",")+`)`, args...).Scan(&n); err != nil {
			return 0, 0, fmt.Errorf("registry: count definitions of changed files: %w", err)
		}
		inPaths += n
	}
	return total, inPaths, nil
}

// chunkStrings splits ss into slices of at most n.
func chunkStrings(ss []string, n int) [][]string {
	var out [][]string
	for len(ss) > n {
		out = append(out, ss[:n])
		ss = ss[n:]
	}
	if len(ss) > 0 {
		out = append(out, ss)
	}
	return out
}
