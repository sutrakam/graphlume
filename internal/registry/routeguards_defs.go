package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// GuardDef is a definition a guard declaration may name.
type GuardDef struct {
	ID         int64
	Name, FQN  string
	Kind       model.EntityKind
	Path       string
	Start, End int
}

// guardDefChunk bounds the names one statement asks for.
const guardDefChunk = 200

// DefinitionsNamed returns the run's classes, functions, methods, constants
// and variables with one of names, outside test code, by name.
func (r *Registry) DefinitionsNamed(ctx context.Context, runID int64, names []string) (map[string][]GuardDef, error) {
	out := map[string][]GuardDef{}
	for start := 0; start < len(names); start += guardDefChunk {
		chunk := names[start:min(start+guardDefChunk, len(names))]
		args := []any{runID, string(model.KindClass), string(model.KindFunction), string(model.KindMethod),
			string(model.KindConstant), string(model.KindVariable), string(model.KindInterface)}
		marks := make([]string, len(chunk))
		for i, n := range chunk {
			marks[i] = "?"
			args = append(args, n)
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line
			  FROM symbols s
			  JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ?
			   AND s.kind IN (?, ?, ?, ?, ?, ?)
			   AND s.name IN (`+strings.Join(marks, ",")+`)
			 ORDER BY f.path, s.start_line, s.id`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: definitions named: %w", err)
		}
		for rows.Next() {
			var d GuardDef
			var kind string
			if err := rows.Scan(&d.ID, &d.Name, &d.FQN, &kind, &d.Path, &d.Start, &d.End); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if isTestSource(d.Path) {
				continue
			}
			d.Kind = model.EntityKind(kind)
			out[d.Name] = append(out[d.Name], d)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// FilesMatchingSuffix returns the indexed files the full-text query matches
// whose path ends with one of suffixes (".py", "/settings.py"), with their
// text. The cost follows the number of matching files. A long file stored as
// several files_fts rows (FTSChunkBytes) is judged whole and returned once.
func (r *Registry) FilesMatchingSuffix(ctx context.Context, runID int64, query string, suffixes []string) ([]FileText, error) {
	if len(suffixes) == 0 {
		return nil, nil
	}
	conds := make([]string, len(suffixes))
	matched, args := `f.id IN (`+ftsMatchedFiles+`)`, []any{query}
	if e := wholeFileQuery(query); e != nil {
		whole, err := r.matchChunked(ctx, runID, e)
		if err != nil {
			return nil, fmt.Errorf("registry: files matching %q: %w", query, err)
		}
		if len(whole.chunked) > 0 {
			matched = `((` + matched + ` AND f.id NOT IN (SELECT value FROM json_each(?)))
		        OR f.id IN (SELECT value FROM json_each(?)))`
			args = append(args, jsonIDs(whole.chunked), jsonIDs(whole.ids()))
		}
	}
	args = append(args, runID)
	for i, s := range suffixes {
		conds[i] = "f.path LIKE ?"
		args = append(args, "%"+s)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, gl_file_blob(fb.zstd, fb.raw_len)
		  FROM files f
		  JOIN file_blobs fb ON fb.file_id = f.id
		 WHERE `+matched+`
		   AND f.index_run_id = ?
		   AND (`+strings.Join(conds, " OR ")+`)
		 ORDER BY f.path`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: files matching %q: %w", query, err)
	}
	defer func() { _ = rows.Close() }()
	var out []FileText
	for rows.Next() {
		var ft FileText
		if err := rows.Scan(&ft.Path, &ft.Content); err != nil {
			return nil, err
		}
		if isTestSource(ft.Path) {
			continue
		}
		out = append(out, ft)
	}
	return out, rows.Err()
}
