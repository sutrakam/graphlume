package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// FileDefinitions returns the definitions in one file of a run, ordered by
// position, with their line ranges: what a reader needs to say which
// definition a file and line fall in without loading the whole symbol table.
// The synthetic per-file caller is not a definition and is left out.
func (r *Registry) FileDefinitions(ctx context.Context, runID, fileID int64) ([]model.Symbol, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, file_id, kind, name, fqn,
		       start_line, start_col, end_line, end_col,
		       COALESCE(signature,''), exported, confidence, source
		  FROM symbols
		 WHERE index_run_id = ? AND file_id = ? AND kind <> 'file'
		 ORDER BY start_line, end_line DESC, id`, runID, fileID)
	if err != nil {
		return nil, fmt.Errorf("registry: file definitions %d: %w", fileID, err)
	}
	defer rows.Close()

	var out []model.Symbol
	for rows.Next() {
		var s model.Symbol
		var kind, conf, src string
		var exported int
		if err := rows.Scan(&s.ID, &s.FileID, &kind, &s.Name, &s.FQN,
			&s.Range.Start.Line, &s.Range.Start.Col, &s.Range.End.Line, &s.Range.End.Col,
			&s.Signature, &exported, &conf, &src); err != nil {
			return nil, fmt.Errorf("registry: file definitions %d: scan: %w", fileID, err)
		}
		s.Kind = model.EntityKind(kind)
		s.Confidence = model.Confidence(conf)
		s.Source = model.SourceType(src)
		s.Exported = exported == 1
		out = append(out, s)
	}
	return out, rows.Err()
}

// FileText returns the indexed text of a file, and false when the index holds
// none for it: a file skipped as too large or binary, or redacted. Read from
// the index, never from disk, like FileContent.
func (r *Registry) FileText(ctx context.Context, runID int64, path string) (string, bool, error) {
	var content string
	err := r.db.QueryRowContext(ctx, `
		SELECT gl_file_text(files_fts.content, ft.codec, ft.z)
		  FROM files_fts
		  JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		  LEFT JOIN file_text ft ON ft.file_id = m.file_id
		  JOIN files f ON f.id = m.file_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("registry: text of %s: %w", path, err)
	}
	return content, true, nil
}
