package registry

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
)

// File rollups: the edge graph summed to files (file_edges) and each file's
// symbol count (file_symbols). See the FILE ROLLUPS section of migration 0001.
//
// Both are caches of `edges` and `symbols`. RefreshFileRollup sums a run's
// rows (and its dependency summaries) from scratch in one pass over its
// definitions and edges (rollupsum.go);
// UpdateFileRollup rewrites only the rows of the files the file_rollup_*
// triggers recorded as touched since the last update, and falls back to the
// full rewrite when that is more than a quarter of the run.

// rollupFullShare is the share of a run's files above which an update
// rewrites every row instead of the touched files' rows. The scoped rewrite
// reads each touched file's edges through two indexes; past a quarter of the
// files one sequential pass over the edges is cheaper.
const rollupFullShare = 4

// execer is the part of *sql.DB and *sql.Tx the rollup statements need.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// RefreshFileRollup rewrites the run's file rollups from its edges and
// symbols, in one transaction. `resolve`, `scip import` and CommitRun call it
// when they finish writing.
func (r *Registry) RefreshFileRollup(ctx context.Context, runID int64) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: file rollup: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := rebuildFileRollup(ctx, tx, runID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: file rollup: commit: %w", err)
	}
	return nil
}

// MarkFileRollupStale records that the run's file rollups will be summed again
// whole, which stops the triggers recording touched files until they are. A
// writer that is about to rewrite most of a run's edges calls it first and
// RefreshFileRollup when it finishes; if it never finishes, the next update
// sums the run whole.
func (r *Registry) MarkFileRollupStale(ctx context.Context, runID int64) error {
	if _, err := r.db.ExecWrite(ctx,
		`INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id) VALUES (?, 0)`, runID); err != nil {
		return fmt.Errorf("registry: file rollup: mark stale: %w", err)
	}
	return nil
}

// UpdateFileRollup brings the run's file rollups up to date with the writes
// recorded since the last update, and reports whether it rewrote the whole
// run. The incremental update calls it when it finishes, whether or not it
// succeeded, so the rollup describes whatever was written.
func (r *Registry) UpdateFileRollup(ctx context.Context, runID int64) (full bool, err error) {
	up, err := r.UpdateFileRollupReport(ctx, runID)
	return up.Full, err
}

// RollupUpdate is what UpdateFileRollupReport did. FilesWritten and
// FilesSkipped count the touched files of a scoped update: those whose
// rollup rows were written again, and those whose row digest was unchanged
// and were left alone. A full rewrite counts neither.
type RollupUpdate struct {
	Full         bool
	FilesWritten int
	FilesSkipped int
}

// UpdateFileRollupReport is UpdateFileRollup, reporting what it wrote.
func (r *Registry) UpdateFileRollupReport(ctx context.Context, runID int64) (up RollupUpdate, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return up, fmt.Errorf("registry: file rollup: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var touched, files, stale int64
	if err := tx.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM file_rollup_dirty d JOIN files f ON f.id = d.file_id
		         WHERE d.index_run_id = ?1 AND f.index_run_id = ?1),
		       (SELECT count(*) FROM files WHERE index_run_id = ?1),
		       (SELECT count(*) FROM file_rollup_dirty WHERE index_run_id = ?1 AND file_id = 0)`,
		runID).Scan(&touched, &files, &stale); err != nil {
		return up, fmt.Errorf("registry: file rollup: count touched files: %w", err)
	}
	switch {
	case stale > 0:
		// A writer marked the run for a full sum and did not get to it.
		up.Full = true
		if err := rebuildFileRollup(ctx, tx, runID); err != nil {
			return up, err
		}
	case touched == 0:
		// No file_edges row to rewrite: only deleted files, whose rows the
		// cascade took. The dependency summaries' directory pairs are keyed
		// by path, which no cascade reaches, so they are summed again.
		if err := updateTouchedDepSummaries(ctx, tx, runID); err != nil {
			return up, err
		}
		if err := forgetTouchedFiles(ctx, tx, runID); err != nil {
			return up, err
		}
	case touched*rollupFullShare > files:
		up.Full = true
		if err := rebuildFileRollup(ctx, tx, runID); err != nil {
			return up, err
		}
	default:
		if up.FilesWritten, up.FilesSkipped, err = updateTouchedFiles(ctx, tx, runID); err != nil {
			return up, err
		}
		if err := updateTouchedDepSummaries(ctx, tx, runID); err != nil {
			return up, err
		}
		if err := forgetTouchedFiles(ctx, tx, runID); err != nil {
			return up, err
		}
	}
	if err := tx.Commit(); err != nil {
		return up, fmt.Errorf("registry: file rollup: commit: %w", err)
	}
	return up, nil
}

// rebuildFileRollup sums every rollup row of the run again, the dependency
// summaries included, in one pass over its definitions and edges
// (rollupsum.go) that writes only the rows that changed, and forgets the
// touched files, which the sum has covered.
func rebuildFileRollup(ctx context.Context, tx rollupTx, runID int64) error {
	files, err := rebuildFileDirs(ctx, tx, runID)
	if err != nil {
		return err
	}
	sums, err := sumRun(ctx, tx, runID, files)
	if err != nil {
		return err
	}
	if err := sums.write(ctx, tx, runID); err != nil {
		return err
	}
	for _, stmt := range []struct{ what, sql string }{
		{"clear file symbols", `DELETE FROM file_symbols WHERE index_run_id = ?`},
		{"count file symbols", `
			INSERT INTO file_symbols (file_id, index_run_id, n)
			SELECT file_id, index_run_id, count(*) FROM symbols
			 WHERE index_run_id = ?1
			 GROUP BY file_id`},
	} {
		if _, err := tx.ExecContext(ctx, stmt.sql, runID); err != nil {
			return fmt.Errorf("registry: file rollup: %s: %w", stmt.what, err)
		}
	}
	if err := writeRunDigests(ctx, tx, runID, sums.fileEdges); err != nil {
		return err
	}
	return forgetTouchedFiles(ctx, tx, runID)
}

// forgetTouchedFiles empties the run's file_rollup_dirty rows, the whole-run
// mark among them: the rollups now cover every write they recorded.
func forgetTouchedFiles(ctx context.Context, tx execer, runID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_rollup_dirty WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: file rollup: forget touched files: %w", err)
	}
	return nil
}

// updateTouchedFiles rewrites the file_edges and file_symbols rows of the
// touched files whose row digest changed, and reports how many it wrote and
// how many it left alone; the caller forgets the touched files once every
// rollup has read them.
//
// The rows are summed first, without writing: every edge from or into a
// touched file, grouped as file_edges groups them. A file's digest
// (rollupDigest) covers its symbol count and each file_edges row it is
// either end of, so a row that changed changes the digest of both of its
// files, and both are written. A file re-resolved to the rows it had (a
// touch, or an edit that moved no definition and no call) is recorded as
// touched by the triggers all the same, and is not written. An edge is read
// once even when both of its files were touched: the two halves of the
// UNION select the edge's id with it.
//
// The sum starts from the touched files: their definitions, then the edges
// from or into them by idx_edges_src and idx_edges_dst. Left to choose,
// SQLite read every edge of the run (a full scan), about a second on a
// 100,000-symbol index, to update a handful of files. CROSS JOIN fixes the
// order.
func updateTouchedFiles(ctx context.Context, tx rollupTx, runID int64) (written, skipped int, err error) {
	const touched = `SELECT d.file_id FROM file_rollup_dirty d JOIN files f ON f.id = d.file_id
	                  WHERE d.index_run_id = ?1 AND f.index_run_id = ?1`

	stored := map[int64][]byte{}
	var ids []int64
	if err := eachRow(ctx, tx, `
		SELECT f.id, f.file_row_digest FROM file_rollup_dirty d JOIN files f ON f.id = d.file_id
		 WHERE d.index_run_id = ?1 AND f.index_run_id = ?1`, runID, func(rows *sql.Rows) error {
		var id int64
		var digest []byte
		if err := rows.Scan(&id, &digest); err != nil {
			return err
		}
		stored[id] = digest
		ids = append(ids, id)
		return nil
	}); err != nil {
		return 0, 0, fmt.Errorf("registry: file rollup: read touched files: %w", err)
	}

	byFile := map[int64][]fileRollupRow{}
	if err := eachRow(ctx, tx, `
		WITH t(id) AS (`+touched+`),
		     x AS (
		       SELECT e.id, e.kind, e.confidence, s.file_id AS sf, d.file_id AS df
		         FROM t CROSS JOIN symbols s ON s.file_id = t.id
		         CROSS JOIN edges_v e ON e.index_run_id = ?1 AND e.src_id = s.id
		         JOIN symbols d ON d.id = e.dst_id
		       UNION
		       SELECT e.id, e.kind, e.confidence, s.file_id, d.file_id
		         FROM t CROSS JOIN symbols d ON d.file_id = t.id
		         CROSS JOIN edges_v e ON e.index_run_id = ?1 AND e.dst_id = d.id
		         JOIN symbols s ON s.id = e.src_id)
		SELECT sf, df, kind, confidence, count(*) FROM x
		 WHERE sf <> df
		 GROUP BY sf, df, kind, confidence`, runID, func(rows *sql.Rows) error {
		var r fileRollupRow
		if err := rows.Scan(&r.src, &r.dst, &r.kind, &r.conf, &r.n); err != nil {
			return err
		}
		if _, ok := stored[r.src]; ok {
			byFile[r.src] = append(byFile[r.src], r)
		}
		if _, ok := stored[r.dst]; ok && r.dst != r.src {
			byFile[r.dst] = append(byFile[r.dst], r)
		}
		return nil
	}); err != nil {
		return 0, 0, fmt.Errorf("registry: file rollup: sum touched files' edges: %w", err)
	}

	nsym := map[int64]int{}
	if err := eachRow(ctx, tx, `
		SELECT s.file_id, count(*) FROM symbols s
		 WHERE s.file_id IN (`+touched+`)
		 GROUP BY s.file_id`, runID, func(rows *sql.Rows) error {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		nsym[id] = n
		return nil
	}); err != nil {
		return 0, 0, fmt.Errorf("registry: file rollup: count touched files' symbols: %w", err)
	}

	changed := map[int64]bool{}
	var changedIDs []int64
	var digests [][]any
	for _, id := range ids {
		digest := rollupDigest(byFile[id], nsym[id])
		if bytes.Equal(digest, stored[id]) {
			skipped++
			continue
		}
		changed[id] = true
		changedIDs = append(changedIDs, id)
		digests = append(digests, []any{id, hex.EncodeToString(digest)})
	}
	if len(changedIDs) == 0 {
		return 0, skipped, nil
	}
	slices.Sort(changedIDs)

	var put [][]any
	seen := map[fileEdgeKey]bool{}
	for _, id := range changedIDs {
		for _, r := range byFile[id] {
			if seen[r.fileEdgeKey] {
				continue
			}
			seen[r.fileEdgeKey] = true
			put = append(put, []any{r.src, r.dst, r.kind, r.conf, r.n})
		}
	}
	var counts [][]any
	for _, id := range changedIDs {
		if n := nsym[id]; n > 0 {
			counts = append(counts, []any{id, n})
		}
	}
	for _, stmt := range []struct {
		what string
		run  func() error
	}{
		{"clear rows from written files", func() error {
			return execIDs(ctx, tx, runID, changedIDs,
				`DELETE FROM file_edges WHERE index_run_id = ?1 AND src_file_id IN (SELECT value FROM json_each(?2))`)
		}},
		{"clear rows into written files", func() error {
			return execIDs(ctx, tx, runID, changedIDs,
				`DELETE FROM file_edges WHERE +index_run_id = ?1 AND dst_file_id IN (SELECT value FROM json_each(?2))`)
		}},
		{"sum written files' edges", func() error {
			return execRows(ctx, tx, runID, put, `
				INSERT INTO file_edges (index_run_id, src_file_id, dst_file_id, kind, confidence, n)
				SELECT ?1, value->>0, value->>1, value->>2, value->>3, value->>4 FROM json_each(?2)`)
		}},
		{"clear written files' symbol counts", func() error {
			return execIDs(ctx, tx, runID, changedIDs,
				`DELETE FROM file_symbols WHERE +index_run_id = ?1 AND file_id IN (SELECT value FROM json_each(?2))`)
		}},
		{"count written files' symbols", func() error {
			return execRows(ctx, tx, runID, counts, `
				INSERT INTO file_symbols (file_id, index_run_id, n)
				SELECT value->>0, ?1, value->>1 FROM json_each(?2)`)
		}},
		{"record written files' digests", func() error { return writeDigests(ctx, tx, runID, digests) }},
	} {
		if err := stmt.run(); err != nil {
			return 0, 0, fmt.Errorf("registry: file rollup: %s: %w", stmt.what, err)
		}
	}
	return len(changedIDs), skipped, nil
}

// fileRollupRow is one file_edges row of a run: its key and count.
type fileRollupRow struct {
	fileEdgeKey
	n int
}

// rollupDigest is a file's row digest (files.file_row_digest): a hash of
// the rollup rows the file is either end of, sorted, and of how many
// definitions it holds. Two sums of the file's rows hash alike exactly when
// writing them would change nothing. rows is sorted in place.
func rollupDigest(rows []fileRollupRow, nsym int) []byte {
	slices.SortFunc(rows, func(a, b fileRollupRow) int {
		if c := compareFileEdgeKeys(a.fileEdgeKey, b.fileEdgeKey); c != 0 {
			return c
		}
		return cmp.Compare(a.n, b.n)
	})
	h := sha256.New()
	var buf [8]byte
	num := func(v int64) {
		binary.BigEndian.PutUint64(buf[:], uint64(v)) //nolint:gosec // G115: hashing the value's bits, sign included
		_, _ = h.Write(buf[:])
	}
	str := func(s string) {
		num(int64(len(s)))
		_, _ = h.Write([]byte(s))
	}
	num(int64(nsym))
	num(int64(len(rows)))
	for _, r := range rows {
		num(r.src)
		num(r.dst)
		str(r.kind)
		str(r.conf)
		num(int64(r.n))
	}
	return h.Sum(nil)
}

// writeRunDigests records the row digest of every file of the run from a
// full sum of its file_edges rows, writing only the digests that differ.
// file_symbols must already hold the run's counts.
func writeRunDigests(ctx context.Context, tx rollupTx, runID int64, fileEdges map[fileEdgeKey]int) error {
	stored := map[int64][]byte{}
	if err := eachRow(ctx, tx, `SELECT id, file_row_digest FROM files WHERE index_run_id = ?`, runID,
		func(rows *sql.Rows) error {
			var id int64
			var digest []byte
			if err := rows.Scan(&id, &digest); err != nil {
				return err
			}
			stored[id] = digest
			return nil
		}); err != nil {
		return fmt.Errorf("registry: file rollup: read file digests: %w", err)
	}
	nsym := map[int64]int{}
	if err := eachRow(ctx, tx, `SELECT file_id, n FROM file_symbols WHERE index_run_id = ?`, runID,
		func(rows *sql.Rows) error {
			var id int64
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				return err
			}
			nsym[id] = n
			return nil
		}); err != nil {
		return fmt.Errorf("registry: file rollup: read symbol counts: %w", err)
	}
	byFile := map[int64][]fileRollupRow{}
	for k, n := range fileEdges {
		r := fileRollupRow{k, n}
		if _, ok := stored[k.src]; ok {
			byFile[k.src] = append(byFile[k.src], r)
		}
		if _, ok := stored[k.dst]; ok && k.dst != k.src {
			byFile[k.dst] = append(byFile[k.dst], r)
		}
	}
	ids := make([]int64, 0, len(stored))
	for id := range stored {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var digests [][]any
	for _, id := range ids {
		if digest := rollupDigest(byFile[id], nsym[id]); !bytes.Equal(digest, stored[id]) {
			digests = append(digests, []any{id, hex.EncodeToString(digest)})
		}
	}
	if err := writeDigests(ctx, tx, runID, digests); err != nil {
		return fmt.Errorf("registry: file rollup: record file digests: %w", err)
	}
	return nil
}

// writeDigests stores row digests, each row a file id and its digest in
// hex.
func writeDigests(ctx context.Context, tx execer, runID int64, digests [][]any) error {
	return execRows(ctx, tx, runID, digests, `
		UPDATE files SET file_row_digest = unhex(j.value->>1)
		  FROM json_each(?2) j
		 WHERE files.id = j.value->>0 AND files.index_run_id = ?1`)
}

// eachRow runs query with runID and calls fn for each row.
func eachRow(ctx context.Context, q rowsQuerier, query string, runID int64, fn func(*sql.Rows) error) error {
	rows, err := q.QueryContext(ctx, query, runID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
