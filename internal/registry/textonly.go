package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// UnparsedFilesNaming lists, by path, up to limit files of the run whose text
// holds name as a word and from which no definition is read: files in a
// language the index stores as text only, and files over the size limit that
// are searchable but not parsed. Detail is the file's language.
//
// A name found nowhere among the definitions may be defined in one of them,
// and an answer that says only "no symbol by that name" would read as absence.
func (r *Registry) UnparsedFilesNaming(ctx context.Context, runID int64, name string, limit int) ([]FileNote, error) {
	phrase := ftsPhrase(name)
	if phrase == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 3
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, f.language, f.size_bytes, f.parse_status, COALESCE(f.parse_error, '')
		  FROM files_fts
		  JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		  JOIN files f         ON f.id = m.file_id
		 WHERE files_fts MATCH ? AND f.index_run_id = ? AND f.parse_status = ?
		 ORDER BY f.path
		 LIMIT 200`, phrase, runID, model.ParseStatusSkipped)
	if err != nil {
		return nil, fmt.Errorf("registry: unparsed files naming %q: %w", name, err)
	}
	defer func() { _ = rows.Close() }()
	var out []FileNote
	for rows.Next() {
		var path, lang, status, perr string
		var size int64
		if err := rows.Scan(&path, &lang, &size, &status, &perr); err != nil {
			return nil, fmt.Errorf("registry: unparsed files naming %q: %w", name, err)
		}
		switch model.ParseReasonOf(status, perr) {
		case model.ParseReasonTextOnly, model.ParseReasonGrammarUnavailable, model.ParseReasonOversized:
		default:
			continue
		}
		if len(out) < limit {
			out = append(out, FileNote{Path: path, SizeBytes: size, Detail: lang})
		}
	}
	return out, rows.Err()
}
