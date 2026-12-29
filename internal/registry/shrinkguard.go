package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// definitionTotalSQL counts from idx_symbols_fold, which holds every symbol but
// the synthetic file callers, and takes off the convention's tables through
// idx_symbols_rare_kinds. Asking each symbol for its signature instead read
// every row of the table: 15 s on 560,000 symbols, before the first file of an
// update was looked at.
const definitionTotalSQL = `
	SELECT (SELECT COUNT(*) FROM symbols INDEXED BY idx_symbols_fold
	         WHERE index_run_id = ?1 AND kind <> '` + FileCallerKind + `')
	     - (SELECT COUNT(*) FROM symbols
	         WHERE index_run_id = ?1 AND kind = 'table' AND kind IN ('endpoint', 'event', 'table', 'package')
	           AND COALESCE(signature, '') = ?2)`

// DefinitionTotals returns how many definitions the run holds, and how many
// of them the files at paths hold. The synthetic callers of files are left
// out: resolve adds one to a file with code outside every definition and
// removes it again when it ends up with no edge, so their number moves with
// binding, not with what the files define; so are the tables that stand on an
// ORM's naming convention (settleConventionTables), for the same reason. Paths the run does not hold count
// zero.
//
// An incremental pass reads both before it replaces any file and again when
// it has finished: what the files it did not change define is the difference,
// and it cannot shrink (pipeline's shrink guard, audit 2).
func (r *Registry) DefinitionTotals(ctx context.Context, runID int64, paths []string) (total, inPaths int, err error) {
	if err := r.db.QueryRowContext(ctx, definitionTotalSQL, runID, model.ConventionTable).Scan(&total); err != nil {
		return 0, 0, fmt.Errorf("registry: count definitions: %w", err)
	}
	for _, batch := range chunkStrings(paths, retractBatch) {
		ph := make([]string, len(batch))
		args := make([]any, 0, len(batch)+3)
		args = append(args, runID, FileCallerKind, model.ConventionTable)
		for i, p := range batch {
			ph[i] = "?"
			args = append(args, p)
		}
		var n int
		//nolint:gosec // G202: only ? placeholders are joined; the paths are bound
		if err := r.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE f.index_run_id = ? AND s.kind <> ? AND NOT (s.kind = 'table' AND COALESCE(s.signature, '') = ?)
			   AND f.path IN (`+strings.Join(ph, ",")+`)`, args...).Scan(&n); err != nil {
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
