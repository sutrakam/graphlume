package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// reclaimTarget is how long one reclaim transaction aims to hold the write
// lock. The chunk size adapts to stay near it.
const reclaimTarget = 200 * time.Millisecond

// ReclaimRetired deletes runs that are neither published nor being written
// (a run retired by a flip publish), a chunk of files per transaction, until
// none is left or budget has passed. At least one chunk runs whatever the
// budget. done reports that nothing is left to reclaim.
func (r *Registry) ReclaimRetired(ctx context.Context, budget time.Duration) (done bool, err error) {
	const pick = `SELECT id FROM index_runs WHERE committed = 0 AND status <> 'indexing' ORDER BY id LIMIT 1`
	start := time.Now()
	chunk := 256
	first := true
	for first || time.Since(start) < budget {
		first = false
		var runID int64
		err := r.db.QueryRowContext(ctx, pick).Scan(&runID)
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		if err != nil {
			return false, fmt.Errorf("registry: reclaim: pick run: %w", err)
		}
		t0 := time.Now()
		if _, err := r.reclaimChunk(ctx, runID, chunk); err != nil {
			return false, err
		}
		switch took := time.Since(t0); {
		case took > reclaimTarget && chunk > 16:
			chunk /= 2
		case took < reclaimTarget/4 && chunk < 8192:
			chunk *= 2
		}
	}
	var left bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(`+pick+`)`).Scan(&left); err != nil {
		return false, fmt.Errorf("registry: reclaim: %w", err)
	}
	return !left, nil
}

// reclaimChunk deletes up to n files of runID with everything hanging off
// them, in one write transaction; when the run has no files left it deletes
// the run itself. finished reports the latter.
func (r *Registry) reclaimChunk(ctx context.Context, runID int64, n int) (finished bool, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return false, fmt.Errorf("registry: reclaim run %d: begin: %w", runID, err)
	}
	defer func() { _ = tx.Rollback() }()
	var committed int
	if err := tx.QueryRowContext(ctx, `SELECT committed FROM index_runs WHERE id = ?`, runID).Scan(&committed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		return false, fmt.Errorf("registry: reclaim run %d: %w", runID, err)
	}
	if committed == 1 {
		return false, fmt.Errorf("registry: reclaim run %d: it is the published run", runID)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, path FROM files WHERE index_run_id = ? ORDER BY id LIMIT ?`, runID, n)
	if err != nil {
		return false, fmt.Errorf("registry: reclaim run %d: list files: %w", runID, err)
	}
	type fileRow struct {
		id   int64
		path string
	}
	var files []fileRow
	for rows.Next() {
		var f fileRow
		if err := rows.Scan(&f.id, &f.path); err != nil {
			_ = rows.Close()
			return false, fmt.Errorf("registry: reclaim run %d: %w", runID, err)
		}
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	_ = rows.Close()

	if len(files) == 0 {
		if err := deleteRunRows(ctx, tx, runID); err != nil {
			return false, fmt.Errorf("registry: reclaim run %d: %w", runID, err)
		}
		return true, tx.Commit()
	}
	// Prepared once per chunk: modernc compiles a statement again on every
	// ExecContext. The definition rows go by the file's id, which names the
	// same symbols deleteDefinitionRows finds by (run, path): a path is
	// unique within a run.
	var ftsDel, defsDel, fileDel *sql.Stmt
	for _, p := range []struct {
		dst  **sql.Stmt
		text string
	}{
		{&ftsDel, `DELETE FROM files_fts WHERE rowid IN (SELECT fts_rowid FROM files_fts_map WHERE file_id = ?)`},
		{&defsDel, `DELETE FROM defs_fts WHERE rowid IN (SELECT id FROM symbols WHERE file_id = ?)`},
		{&fileDel, `DELETE FROM files WHERE id = ?`},
	} {
		st, err := tx.PrepareContext(ctx, p.text)
		if err != nil {
			return false, fmt.Errorf("registry: reclaim run %d: prepare: %w", runID, err)
		}
		defer func() { _ = st.Close() }()
		*p.dst = st
	}
	for _, f := range files {
		if _, err := ftsDel.ExecContext(ctx, f.id); err != nil {
			return false, fmt.Errorf("registry: reclaim %s: fts: %w", f.path, err)
		}
		if _, err := defsDel.ExecContext(ctx, f.id); err != nil {
			return false, fmt.Errorf("registry: reclaim %s: delete definition text: %w", f.path, err)
		}
		if _, err := fileDel.ExecContext(ctx, f.id); err != nil {
			return false, fmt.Errorf("registry: reclaim %s: %w", f.path, err)
		}
	}
	return false, tx.Commit()
}
