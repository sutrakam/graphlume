package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/sutrakam/graphlume/pkg/model"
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
	// The expression matches row by row: a file of several rows is judged
	// as a whole, so a word in one piece and its partner in another still
	// keep the file (the caller concludes absence from what is left out).
	whole, err := r.chunkedFilesHolding(ctx, runID, sets)
	if err != nil {
		return nil, false, fmt.Errorf("registry: files holding words: %w", err)
	}
	for id := range whole {
		ids[id] = struct{}{}
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.id
		  FROM files f
		 WHERE f.id IN (`+ftsMatchedFiles+`) AND f.index_run_id = ?`, expr.String(), runID)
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

// chunkedFilesHolding returns the run's files stored as several files_fts rows
// (FTSChunkBytes) whose text, taken whole, holds every word of at least one of
// sets. A full-text query that needs all its words matches one row at a time,
// so it cannot see such a file whole; each word is looked up on its own here
// and the sets are judged per file. A word is matched as FilesHoldingWords
// matches it, a phrase when it has a space; one with no letter or digit is
// held by no file. Nil when the run has no such file, which is the usual case.
func (r *Registry) chunkedFilesHolding(ctx context.Context, runID int64, sets [][]string) (map[int64]struct{}, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT m.file_id
		  FROM files_fts_map m
		  JOIN files f ON f.id = m.file_id
		 WHERE f.index_run_id = ?
		 GROUP BY m.file_id
		HAVING count(*) > 1`, runID)
	if err != nil {
		return nil, err
	}
	var chunked []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		chunked = append(chunked, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(chunked) == 0 {
		return nil, nil
	}
	idsJSON, err := json.Marshal(chunked)
	if err != nil {
		return nil, err
	}
	holds := map[string]map[int64]bool{}
	for _, set := range sets {
		for _, w := range set {
			if _, done := holds[w]; done {
				continue
			}
			holds[w] = map[int64]bool{}
			if strings.IndexFunc(w, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) < 0 {
				continue
			}
			wr, err := r.db.QueryContext(ctx, `
				SELECT DISTINCT m.file_id
				  FROM files_fts
				  JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
				 WHERE files_fts MATCH ? AND m.file_id IN (SELECT value FROM json_each(?))`,
				`content : "`+strings.ReplaceAll(w, `"`, `""`)+`"`, string(idsJSON))
			if err != nil {
				return nil, err
			}
			for wr.Next() {
				var id int64
				if err := wr.Scan(&id); err != nil {
					_ = wr.Close()
					return nil, err
				}
				holds[w][id] = true
			}
			if err := wr.Close(); err != nil {
				return nil, err
			}
		}
	}
	out := map[int64]struct{}{}
	for _, id := range chunked {
		for _, set := range sets {
			all := len(set) > 0
			for _, w := range set {
				all = all && holds[w][id]
			}
			if all {
				out[id] = struct{}{}
				break
			}
		}
	}
	return out, nil
}

// chunkedFilesHoldingJSON is chunkedFilesHolding as a JSON array of ids, for
// a statement that reads f.id IN (SELECT value FROM json_each(?)).
func (r *Registry) chunkedFilesHoldingJSON(ctx context.Context, runID int64, sets [][]string) (string, error) {
	held, err := r.chunkedFilesHolding(ctx, runID, sets)
	if err != nil {
		return "", err
	}
	ids := make([]int64, 0, len(held))
	for id := range held {
		ids = append(ids, id)
	}
	b, err := json.Marshal(ids)
	return string(b), err
}
