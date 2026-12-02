package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"sort"
)

const outcomeDigestVersion = "github.com/satyendrakumarsingh/graphlume/reference-outcomes/v1"

// emptyOutcome is the outcome digest of a file holding no references.
var emptyOutcome = func() string {
	h := sha256.New()
	hashStr(h, outcomeDigestVersion)
	return hex.EncodeToString(h.Sum(nil))
}()

// ReferenceOutcomesByFile returns a digest of every file's reference outcomes,
// for every file of the run (a file with no references has emptyOutcome).
//
// It is the "Changed" side of the selection-superset check: a file whose
// digest differs between two full indexes is a file an incremental pass
// between them had to re-resolve. A bound reference's target is hashed as
// (path, fqn, kind, ordinal among the file's symbols with that fqn and kind,
// ordered by position), never by line, so a body edit that only moves a
// definition does not make its callers "change".
func (r *Registry) ReferenceOutcomesByFile(ctx context.Context, runID int64) (map[string]string, error) {
	out := map[string]string{}
	files, err := r.db.QueryContext(ctx, `SELECT path FROM files WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: outcomes: %w", err)
	}
	for files.Next() {
		var p string
		if err := files.Scan(&p); err != nil {
			_ = files.Close()
			return nil, fmt.Errorf("registry: outcomes: %w", err)
		}
		out[p] = emptyOutcome
	}
	if err := files.Err(); err != nil {
		_ = files.Close()
		return nil, fmt.Errorf("registry: outcomes: %w", err)
	}
	_ = files.Close()

	rows, err := r.db.QueryContext(ctx, `
		WITH ord AS (
			SELECT s.id, f.path, s.fqn, s.kind,
			       ROW_NUMBER() OVER (PARTITION BY s.file_id, s.fqn, s.kind ORDER BY s.start_line, s.start_col) AS n
			  FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ?1)
		SELECT rf.path, r.name, r.kind, r.receiver, r.receiver_kind,
		       CAST(r.start_line AS TEXT), CAST(r.start_col AS TEXT), CAST(r.arg_count AS TEXT),
		       r.resolution, r.resolution_source, CAST(r.external AS TEXT),
		       COALESCE(o.path,''), COALESCE(o.fqn,''), COALESCE(o.kind,''), CAST(COALESCE(o.n,0) AS TEXT)
		  FROM symbol_references r
		  JOIN files rf ON rf.id = r.file_id
		  LEFT JOIN ord o ON o.id = r.resolved_symbol_id
		 WHERE r.index_run_id = ?1
		 ORDER BY 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: outcomes: %w", err)
	}
	defer rows.Close()
	vals := make([]string, 15)
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	cur := ""
	var h hash.Hash
	flush := func() {
		if h != nil {
			out[cur] = hex.EncodeToString(h.Sum(nil))
		}
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("registry: outcomes: scan: %w", err)
		}
		if h == nil || vals[0] != cur {
			flush()
			cur = vals[0]
			h = sha256.New()
			hashStr(h, outcomeDigestVersion)
		}
		hashInt(h, int64(len(vals)-1))
		for _, v := range vals[1:] {
			hashStr(h, v)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: outcomes: %w", err)
	}
	flush()
	return out, nil
}

// ChangedReferenceFiles returns the files of after whose outcome digest
// differs from before's, or that before lacks, sorted. Files only in before
// no longer exist and cannot be re-resolved, so they are not returned.
func ChangedReferenceFiles(before, after map[string]string) []string {
	var out []string
	for p, d := range after {
		if b, ok := before[p]; !ok || b != d {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}
