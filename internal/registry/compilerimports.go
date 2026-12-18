package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// CompilerImport records one compiler index a pass imported into a run: the
// project it covers, the cache key it was built under, and the digest of the
// proof state its files held right after the import.
type CompilerImport struct {
	Project     string // pipeline's projectID: language + "\x00" + dir
	CacheKey    string
	ProofDigest string
}

// RecordCompilerImports upserts rows per (run, project) in one transaction.
func (r *Registry) RecordCompilerImports(ctx context.Context, runID int64, rows []CompilerImport) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: record compiler imports: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	st := newTxStmts(tx)
	for _, row := range rows {
		if _, err := st.exec(ctx, `
			INSERT INTO compiler_imports (index_run_id, project, cache_key, proof_digest) VALUES (?, ?, ?, ?)
			ON CONFLICT (index_run_id, project) DO UPDATE SET cache_key = excluded.cache_key, proof_digest = excluded.proof_digest`,
			runID, row.Project, row.CacheKey, row.ProofDigest); err != nil {
			return fmt.Errorf("registry: record compiler imports: %w", err)
		}
	}
	return tx.Commit()
}

// CompilerImports returns the run's compiler import records keyed by project.
func (r *Registry) CompilerImports(ctx context.Context, runID int64) (map[string]CompilerImport, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT project, cache_key, proof_digest FROM compiler_imports WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: compiler imports: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]CompilerImport{}
	for rows.Next() {
		var c CompilerImport
		if err := rows.Scan(&c.Project, &c.CacheKey, &c.ProofDigest); err != nil {
			return nil, fmt.Errorf("registry: compiler imports: %w", err)
		}
		out[c.Project] = c
	}
	return out, rows.Err()
}

// CompilerProofDigest is a SHA-256 (hex) over the run's state that a compiler
// import writes, for the files of the given languages under dir ("." or "" is
// every file): per file in path order, its path, content hash, coverage tool,
// count and id total of the edges it evidences grouped by source, count and
// key total of its edge withdrawals, and count and resolved_symbol_id total
// of its references grouped by (resolution, resolution_source,
// prior_resolution).
//
// Row ids only grow, so a delete-and-reinsert moves the id total even when
// the counts match. edge_withdrawals has no row id; its total is over the
// endpoints and line of each withdrawal.
//
// A file's edges are read from edges itself, by its file id or (for an edge
// stored by path) its path: filtering edges_v on evidence_file reads every
// edge of the run once per file, which on prometheus (1,800 files, 250,000
// edges) was 168 of the 200 seconds `graphlume resolve` took. The value is
// the one the edges_v statement gave, so a recorded digest still compares.
const compilerProofDigestSQL = `
	SELECT f.path, f.content_hash,
	       COALESCE((SELECT tool FROM compiler_coverage c WHERE c.index_run_id = f.index_run_id AND c.file_id = f.id), ''),
	       COALESCE((SELECT group_concat(source || ':' || n || ':' || s, ',') FROM (
	           SELECT (SELECT es.name FROM edge_sources es WHERE es.id = x.source_id) AS source, count(*) n, total(x.id) s FROM (
	               SELECT e.id, e.source_id FROM edges e
	                WHERE e.evidence_file_id = f.id AND e.index_run_id = f.index_run_id
	               UNION ALL
	               SELECT e.id, e.source_id FROM edges e
	                WHERE e.evidence_path = f.path AND e.index_run_id = f.index_run_id AND e.evidence_file_id IS NULL) x
	            GROUP BY x.source_id ORDER BY source)), ''),
	       (SELECT count(*) || ':' || total(src_id + dst_id + evidence_line) FROM edge_withdrawals
	         WHERE index_run_id = f.index_run_id AND evidence_file = f.path),
	       COALESCE((SELECT group_concat(resolution || ':' || resolution_source || ':' || prior_resolution || ':' || n || ':' || s, ',') FROM (
	           SELECT resolution, resolution_source, prior_resolution, count(*) n, total(COALESCE(resolved_symbol_id, 0)) s
	             FROM symbol_references WHERE file_id = f.id
	            GROUP BY 1, 2, 3 ORDER BY 1, 2, 3)), '')
	  FROM files f
	 WHERE f.index_run_id = ?
	   AND f.language IN (SELECT value FROM json_each(?))
	   AND (? IN ('', '.') OR f.path LIKE ? || '/%' ESCAPE '\')
	 ORDER BY f.path`

func (r *Registry) CompilerProofDigest(ctx context.Context, runID int64, dir string, languages []string) (string, error) {
	langs, err := json.Marshal(languages)
	if err != nil {
		return "", err
	}
	if languages == nil {
		langs = []byte("[]")
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(dir)
	rows, err := r.db.QueryContext(ctx, compilerProofDigestSQL, runID, string(langs), dir, esc)
	if err != nil {
		return "", fmt.Errorf("registry: compiler proof digest: %w", err)
	}
	defer func() { _ = rows.Close() }()
	h := sha256.New()
	for rows.Next() {
		var f [6]string
		if err := rows.Scan(&f[0], &f[1], &f[2], &f[3], &f[4], &f[5]); err != nil {
			return "", fmt.Errorf("registry: compiler proof digest: %w", err)
		}
		_, _ = h.Write([]byte(strings.Join(f[:], "\x00") + "\n"))
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("registry: compiler proof digest: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
