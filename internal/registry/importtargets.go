package registry

import (
	"context"
	"fmt"
	"sort"
)

// ImportTargets is what one file's imports resolve to.
type ImportTargets struct {
	Paths []string
	Wide  bool
}

// FileImportTargets is one file's targets as the resolver computed them, by id.
type FileImportTargets struct {
	FileID  int64
	Targets []int64
	Wide    bool
}

// SetImportTargets replaces the recorded import targets of the given files, in
// one transaction.
func (r *Registry) SetImportTargets(ctx context.Context, runID int64, rows []FileImportTargets) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: import targets: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	st := newTxStmts(tx)
	for _, row := range rows {
		if _, err := st.exec(ctx, `DELETE FROM file_import_targets WHERE file_id = ?`, row.FileID); err != nil {
			return fmt.Errorf("registry: import targets: %w", err)
		}
		// -1 marks a file whose targets were recorded, so that one with no
		// target is told from one the resolver has not reached; 0 marks wide.
		targets := append([]int64{-1}, row.Targets...)
		if row.Wide {
			targets = append(targets, 0)
		}
		for _, t := range targets {
			if _, err := st.exec(ctx, `
				INSERT OR IGNORE INTO file_import_targets (file_id, index_run_id, target_id) VALUES (?, ?, ?)`,
				row.FileID, runID, t); err != nil {
				return fmt.Errorf("registry: import targets: %w", err)
			}
		}
	}
	return tx.Commit()
}

// ImportTargetsOf reads one file's recorded targets, by path.
func (r *Registry) ImportTargetsOf(ctx context.Context, runID int64, path string) (ImportTargets, error) {
	var out ImportTargets
	rows, err := r.db.QueryContext(ctx, `
		SELECT t.target_id, COALESCE(d.path, '') FROM file_import_targets t
		  JOIN files f ON f.id = t.file_id
		  LEFT JOIN files d ON d.id = t.target_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path)
	if err != nil {
		return out, fmt.Errorf("registry: import targets of %s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return out, err
		}
		if id == 0 {
			out.Wide = true
			continue
		}
		if id > 0 && p != "" {
			out.Paths = append(out.Paths, p)
		}
	}
	sort.Strings(out.Paths)
	return out, rows.Err()
}

// FilesImportingFiles is the files whose recorded imports resolve to any of
// the given files. wide reports whether any file of the run has a wide row, or
// has imports and no row at all (an index from before the table, or a file the
// resolver has not reached): then a caller must not narrow by imports.
func (r *Registry) FilesImportingFiles(ctx context.Context, runID int64, targets []int64) (ids []int64, wide bool, err error) {
	if wide, err = r.importTargetsWide(ctx, runID); err != nil {
		return nil, false, err
	}
	ids, err = r.fileIDs(ctx, `
		SELECT DISTINCT file_id FROM file_import_targets
		 WHERE index_run_id = ? AND target_id IN (SELECT value FROM json_each(?))`, runID, jsonIDs(targets))
	return ids, wide, err
}

// FilesImportingEachFile is FilesImportingFiles for each target separately,
// in one query: target → the files whose recorded imports resolve to it, in
// ascending id order. A target nothing imports is absent. wide is as
// FilesImportingFiles reports it, and is a property of the run, not of any
// one target.
func (r *Registry) FilesImportingEachFile(ctx context.Context, runID int64, targets []int64) (map[int64][]int64, bool, error) {
	wide, err := r.importTargetsWide(ctx, runID)
	if err != nil {
		return nil, false, err
	}
	out := map[int64][]int64{}
	if len(targets) == 0 {
		return out, wide, nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT target_id, file_id FROM file_import_targets
		 WHERE index_run_id = ? AND target_id IN (SELECT value FROM json_each(?))
		 ORDER BY target_id, file_id`, runID, jsonIDs(targets))
	if err != nil {
		return nil, false, fmt.Errorf("registry: importers of each file: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var target, id int64
		if err := rows.Scan(&target, &id); err != nil {
			return nil, false, err
		}
		out[target] = append(out[target], id)
	}
	return out, wide, rows.Err()
}

// importTargetsWide reports whether any file of the run has a wide row, or
// has imports and no row at all; see FilesImportingFiles.
func (r *Registry) importTargetsWide(ctx context.Context, runID int64) (wide bool, err error) {
	if err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM file_import_targets WHERE index_run_id = ? AND target_id = 0)
		    OR EXISTS (SELECT 1 FROM files f WHERE f.index_run_id = ?
		                 AND NOT EXISTS (SELECT 1 FROM file_import_targets t WHERE t.file_id = f.id)
		                 AND EXISTS (SELECT 1 FROM file_imports i WHERE i.file_id = f.id))`,
		runID, runID).Scan(&wide); err != nil {
		return false, fmt.Errorf("registry: import coverage: %w", err)
	}
	return wide, nil
}
