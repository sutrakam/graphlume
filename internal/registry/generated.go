package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// GeneratedFrom is one row of migration 0003's generated_from table: a file a
// code generator wrote, and one source its header names. A header that names
// no source is one row with an empty SourcePath.
type GeneratedFrom struct {
	// Path is the generated file. Filled on reads; ignored on writes, where
	// the file id says which file.
	Path       string
	Generator  string
	SourcePath string
	MarkerLine int
	SourceLine int
}

// validateGenerated refuses a row the table's CHECKs would refuse, with the
// reason, before anything is written. Rows are stored in the order given,
// which is the header's: the position is the row's ordinal.
func validateGenerated(rows []GeneratedFrom) error {
	for _, g := range rows {
		if g.MarkerLine < 1 || g.SourceLine < 0 {
			return fmt.Errorf("registry: generated_from: marker line %d, source line %d", g.MarkerLine, g.SourceLine)
		}
	}
	return nil
}

const insertGeneratedSQL = `
	INSERT OR IGNORE INTO generated_from
		(index_run_id, file_id, ordinal, generator, source_path, marker_line, source_line)
	VALUES (?,?,?,?,?,?,?)`

// AddGeneratedFrom records a file's generated-code header on the full index
// path.
func (w *Writer) AddGeneratedFrom(ctx context.Context, fileID int64, rows []GeneratedFrom) error {
	if w.failed != nil {
		return w.failed
	}
	if len(rows) == 0 {
		return nil
	}
	if fileID == 0 {
		return w.fail(errors.New("registry: AddGeneratedFrom: file id must be set"))
	}
	if err := validateGenerated(rows); err != nil {
		return w.fail(err)
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	for i, g := range rows {
		if _, err := w.tx.ExecContext(ctx, insertGeneratedSQL,
			w.runID, fileID, i, g.Generator, g.SourcePath, g.MarkerLine, g.SourceLine); err != nil {
			return w.fail(fmt.Errorf("registry: add generated_from for file %d: %w", fileID, err))
		}
	}
	return w.rotate(ctx)
}

// AddGeneratedFrom records a file's generated-code header on the incremental
// path, after ReplaceFile has recreated the file row (whose deletion took the
// old rows with it).
func (r *Registry) AddGeneratedFrom(ctx context.Context, runID, fileID int64, rows []GeneratedFrom) error {
	if len(rows) == 0 {
		return nil
	}
	if fileID == 0 {
		return errors.New("registry: AddGeneratedFrom: file id must be set")
	}
	if err := validateGenerated(rows); err != nil {
		return err
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: add generated_from: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := addGeneratedFromTx(ctx, tx, runID, fileID, rows); err != nil {
		return err
	}
	return tx.Commit()
}

// addGeneratedFromTx is AddGeneratedFrom on a caller's transaction.
func addGeneratedFromTx(ctx context.Context, tx *sql.Tx, runID, fileID int64, rows []GeneratedFrom) error {
	if len(rows) == 0 {
		return nil
	}
	if fileID == 0 {
		return errors.New("registry: AddGeneratedFrom: file id must be set")
	}
	if err := validateGenerated(rows); err != nil {
		return err
	}
	for i, g := range rows {
		if _, err := tx.ExecContext(ctx, insertGeneratedSQL,
			runID, fileID, i, g.Generator, g.SourcePath, g.MarkerLine, g.SourceLine); err != nil {
			return fmt.Errorf("registry: add generated_from for file %d: %w", fileID, err)
		}
	}
	return nil
}

// GeneratedFromFor returns the generated_from rows of the given files, keyed
// by path, each file's rows in header order. A path with no rows is a file no
// header marks as generated, or one the index does not hold.
func (r *Registry) GeneratedFromFor(ctx context.Context, runID int64, paths []string) (map[string][]GeneratedFrom, error) {
	out := map[string][]GeneratedFrom{}
	seen := map[string]bool{}
	var uniq []string
	for _, p := range paths {
		if p != "" && !seen[p] {
			seen[p] = true
			uniq = append(uniq, p)
		}
	}
	const chunk = 400
	for start := 0; start < len(uniq); start += chunk {
		part := uniq[start:min(start+chunk, len(uniq))]
		args := make([]any, 0, len(part)+1)
		args = append(args, runID)
		for _, p := range part {
			args = append(args, p)
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT f.path, g.generator, g.source_path, g.marker_line, g.source_line
			  FROM generated_from g
			  JOIN files f ON f.id = g.file_id
			 WHERE f.index_run_id = ? AND f.path IN (?`+strings.Repeat(",?", len(part)-1)+`)
			 ORDER BY f.path, g.ordinal`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: generated_from: %w", err)
		}
		for rows.Next() {
			var g GeneratedFrom
			if err := rows.Scan(&g.Path, &g.Generator, &g.SourcePath, &g.MarkerLine, &g.SourceLine); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: generated_from: scan: %w", err)
			}
			out[g.Path] = append(out[g.Path], g)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// IndexedPaths reports which of paths are files of the run.
func (r *Registry) IndexedPaths(ctx context.Context, runID int64, paths []string) (map[string]bool, error) {
	sizes, err := r.FileSizes(ctx, runID, paths)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(sizes))
	for p := range sizes {
		out[p] = true
	}
	return out, nil
}

// FilesEndingWith returns the run's files whose path is suffix or ends with
// "/"+suffix, sorted, at most limit of them, and how many there are in all.
// suffix is matched whole path components at a time, never mid-name:
// "user.proto" does not match "superuser.proto". Case counts, as it does in
// a path on disk: SQLite's LIKE ignores it, so LIKE only narrows the scan.
func (r *Registry) FilesEndingWith(ctx context.Context, runID int64, suffix string, limit int) ([]string, int, error) {
	suffix = strings.TrimPrefix(suffix, "/")
	if suffix == "" {
		return nil, 0, nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT path FROM files
		 WHERE index_run_id = ? AND (path = ? OR path LIKE ? ESCAPE '\')
		 ORDER BY path`, runID, suffix, "%/"+likeEscape(suffix))
	if err != nil {
		return nil, 0, fmt.Errorf("registry: files ending with %q: %w", suffix, err)
	}
	defer rows.Close()
	var out []string
	total := 0
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, 0, fmt.Errorf("registry: files ending with %q: scan: %w", suffix, err)
		}
		if p != suffix && !strings.HasSuffix(p, "/"+suffix) {
			continue
		}
		total++
		if limit <= 0 || len(out) < limit {
			out = append(out, p)
		}
	}
	return out, total, rows.Err()
}
