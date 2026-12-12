package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// FileDefinitions returns the definitions in one file of a run, ordered by
// position, with their line ranges, parameter counts and signature hashes: what a reader needs to say which
// definition a file and line fall in without loading the whole symbol table.
// The synthetic per-file caller is not a definition and is left out.
func (r *Registry) FileDefinitions(ctx context.Context, runID, fileID int64) ([]model.Symbol, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, file_id, kind, name, fqn,
		       start_line, start_col, end_line, end_col,
		       COALESCE(signature,''), exported, confidence, source,
		       param_count, COALESCE(sig_hash, 0)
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
			&s.Signature, &exported, &conf, &src, &s.ParamCount, &s.SigHash); err != nil {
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
		SELECT gl_file_blob(fb.zstd, fb.raw_len)
		  FROM files_fts
		  JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		  JOIN file_blobs fb ON fb.file_id = m.file_id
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

// FilesHoldingWords returns the ids of the run's files whose indexed text
// (files_fts content) holds every word of at least one of sets, each word
// matched as the full-text index splits it. It narrows which files' stored
// text a caller must read: a file the index says lacks a word cannot contain
// it. ok is false when some set has no word the index can match (nothing
// alphanumeric), and the caller must read every file.
func (r *Registry) FilesHoldingWords(ctx context.Context, runID int64, sets [][]string) (ids map[int64]struct{}, ok bool, err error) {
	var expr strings.Builder
	for _, set := range sets {
		var terms []string
		for _, w := range set {
			if strings.IndexFunc(w, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) < 0 {
				continue
			}
			terms = append(terms, `content : "`+strings.ReplaceAll(w, `"`, `""`)+`"`)
		}
		if len(terms) == 0 {
			return nil, false, nil
		}
		if expr.Len() > 0 {
			expr.WriteString(" OR ")
		}
		expr.WriteString("(" + strings.Join(terms, " AND ") + ")")
	}
	ids = map[int64]struct{}{}
	if expr.Len() == 0 {
		return ids, true, nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT m.file_id
		  FROM files_fts
		  JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		  JOIN files f ON f.id = m.file_id
		 WHERE files_fts MATCH ? AND f.index_run_id = ?`, expr.String(), runID)
	if err != nil {
		return nil, false, fmt.Errorf("registry: files holding words: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, false, fmt.Errorf("registry: files holding words: %w", err)
		}
		ids[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("registry: files holding words: %w", err)
	}
	return ids, true, nil
}
