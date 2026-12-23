package registry

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Reads of some files' rows, for patching an in-memory view of a run (the
// context catalogue, the semantic matrix) with the files the change log
// named (ChangedFilesSince) instead of reading the run whole. Each returns
// the rows Files, Symbols and EmbeddingSigns would return for those files.

// runArgs returns runID followed by ids, as query arguments.
func runArgs(runID int64, ids []int64) []any {
	args := make([]any, 0, len(ids)+1)
	args = append(args, runID)
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}

// FilesByIDs returns the run's files among ids, ordered by path. An id the
// run no longer holds is absent.
func (r *Registry) FilesByIDs(ctx context.Context, runID int64, ids []int64) ([]model.File, error) {
	var out []model.File
	for start := 0; start < len(ids); start += idChunk {
		chunk := ids[start:min(start+idChunk, len(ids))]
		rows, err := r.db.QueryContext(ctx, `
			SELECT id, path, language, content_hash, size_bytes, mod_time_unix,
			       parse_status, COALESCE(parse_error,''), detected_by, extractor_version
			  FROM files WHERE index_run_id = ? AND id IN (`+placeholders(len(chunk))+`)
			 ORDER BY path`, runArgs(runID, chunk)...)
		if err != nil {
			return nil, fmt.Errorf("registry: files by id: %w", err)
		}
		for rows.Next() {
			var f model.File
			if err := rows.Scan(&f.ID, &f.Path, &f.Language, &f.ContentHash, &f.SizeBytes,
				&f.ModTimeUnix, &f.ParseStatus, &f.ParseError, &f.DetectedBy, &f.ExtractorVersion); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: files by id: scan: %w", err)
			}
			out = append(out, f)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, fmt.Errorf("registry: files by id: %w", err)
		}
	}
	return out, nil
}

// SymbolsInFiles returns the run's symbols in the given files, as Symbols
// reads them (file rows excepted).
func (r *Registry) SymbolsInFiles(ctx context.Context, runID int64, fileIDs []int64) ([]model.Symbol, error) {
	var out []model.Symbol
	for start := 0; start < len(fileIDs); start += idChunk {
		chunk := fileIDs[start:min(start+idChunk, len(fileIDs))]
		rows, err := r.db.QueryContext(ctx, `
			SELECT s.id, s.file_id, s.kind, s.name, s.fqn,
			       s.start_line, s.start_col, s.end_line, s.end_col,
			       COALESCE(s.signature,''), COALESCE(s.doc,''), s.exported, s.confidence, s.source,
			       s.param_count, s.flags
			  FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ? AND s.kind <> 'file' AND s.file_id IN (`+placeholders(len(chunk))+`)
			 ORDER BY f.path, s.start_line, s.fqn`, runArgs(runID, chunk)...)
		if err != nil {
			return nil, fmt.Errorf("registry: symbols in files: %w", err)
		}
		out, err = scanSymbolRows(rows, out)
		if err != nil {
			return nil, fmt.Errorf("registry: symbols in files: %w", err)
		}
	}
	return out, nil
}

// DeprecatedSymbols returns the symbols of the run their authors marked
// deprecated, as Symbols reads them.
func (r *Registry) DeprecatedSymbols(ctx context.Context, runID int64) ([]model.Symbol, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.file_id, s.kind, s.name, s.fqn,
		       s.start_line, s.start_col, s.end_line, s.end_col,
		       COALESCE(s.signature,''), COALESCE(s.doc,''), s.exported, s.confidence, s.source,
		       s.param_count, s.flags
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind <> 'file' AND s.flags & ? <> 0
		 ORDER BY f.path, s.start_line, s.fqn`, runID, model.SymbolFlagDeprecated)
	if err != nil {
		return nil, fmt.Errorf("registry: deprecated symbols: %w", err)
	}
	out, err := scanSymbolRows(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("registry: deprecated symbols: %w", err)
	}
	return out, nil
}

// SymbolRowsByIDs returns the run's symbols among ids, as Symbols reads them
// (file rows excepted), in no order across chunks of ids.
func (r *Registry) SymbolRowsByIDs(ctx context.Context, runID int64, ids []int64) ([]model.Symbol, error) {
	var out []model.Symbol
	for start := 0; start < len(ids); start += idChunk {
		chunk := ids[start:min(start+idChunk, len(ids))]
		rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.file_id, s.kind, s.name, s.fqn,
		       s.start_line, s.start_col, s.end_line, s.end_col,
		       COALESCE(s.signature,''), COALESCE(s.doc,''), s.exported, s.confidence, s.source,
		       s.param_count, s.flags
		  FROM symbols s
		 WHERE s.index_run_id = ? AND s.kind <> 'file' AND s.id IN (`+placeholders(len(chunk))+`)
		 ORDER BY s.id`, runArgs(runID, chunk)...)
		if err != nil {
			return nil, fmt.Errorf("registry: symbols by id: %w", err)
		}
		out, err = scanSymbolRows(rows, out)
		if err != nil {
			return nil, fmt.Errorf("registry: symbols by id: %w", err)
		}
	}
	return out, nil
}

// scanSymbolRows appends the rows of a Symbols-shaped query to out and
// closes rows.
func scanSymbolRows(rows *sql.Rows, out []model.Symbol) ([]model.Symbol, error) {
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s model.Symbol
		var kind, conf, src string
		var exported, params, flags int
		if err := rows.Scan(&s.ID, &s.FileID, &kind, &s.Name, &s.FQN,
			&s.Range.Start.Line, &s.Range.Start.Col, &s.Range.End.Line, &s.Range.End.Col,
			&s.Signature, &s.Doc, &exported, &conf, &src, &params, &flags); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		s.Deprecated = flags&model.SymbolFlagDeprecated != 0
		s.ParamCount = model.Arity(params)
		s.Kind = model.EntityKind(kind)
		s.Confidence = model.Confidence(conf)
		s.Source = model.SourceType(src)
		s.Exported = exported == 1
		out = append(out, s)
	}
	return out, rows.Err()
}

// SignRow is one stored vector's sign bits with the symbol's file.
type SignRow struct {
	SymbolID int64
	FileID   int64
	Path     string
	Bits     []byte
}

// EmbeddingSignsInFiles returns the sign bits EmbeddingSigns returns, with
// each symbol's file, for the run's symbols in fileIDs, or in every file
// when fileIDs is nil. Rows are ordered by symbol id.
func (r *Registry) EmbeddingSignsInFiles(ctx context.Context, runID int64, fileIDs []int64) ([]SignRow, error) {
	const head = `
		SELECT e.symbol_id, s.file_id, f.path, e.vec_bin
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND e.scale <> 0`
	if fileIDs == nil {
		return r.signRows(ctx, head+` ORDER BY e.symbol_id`, runID)
	}
	var out []SignRow
	for start := 0; start < len(fileIDs); start += idChunk {
		chunk := fileIDs[start:min(start+idChunk, len(fileIDs))]
		got, err := r.signRows(ctx, head+` AND s.file_id IN (`+placeholders(len(chunk))+`) ORDER BY e.symbol_id`,
			runArgs(runID, chunk)...)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	if len(fileIDs) > idChunk {
		sortSignRows(out)
	}
	return out, nil
}

func (r *Registry) signRows(ctx context.Context, query string, args ...any) ([]SignRow, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: embedding signs in files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SignRow
	interned := map[string]string{}
	for rows.Next() {
		var row SignRow
		var p sql.RawBytes
		if err := rows.Scan(&row.SymbolID, &row.FileID, &p, &row.Bits); err != nil {
			return nil, fmt.Errorf("registry: embedding signs in files: scan: %w", err)
		}
		path, ok := interned[string(p)]
		if !ok {
			path = string(p)
			interned[path] = path
		}
		row.Path = path
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: embedding signs in files: %w", err)
	}
	return out, nil
}

func sortSignRows(rows []SignRow) {
	slices.SortFunc(rows, func(a, b SignRow) int { return cmp.Compare(a.SymbolID, b.SymbolID) })
}
