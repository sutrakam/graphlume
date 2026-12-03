package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Reads for a walk that loads only the part of the graph it reaches.
//
// Edges and Symbols read a whole run: 475k edges and 258k symbols on a
// 17,700-file repository, 5-9 s and about 700 MB for one taint call. A walk
// from a few entry points needs the edges out of (or into) the definitions it
// has reached so far, one frontier at a time, and the definitions at their
// far ends. Each read here takes a frontier of any size as one JSON array
// (json_each), so a frontier is one statement, never a statement per id, and
// is probed through an index on the run and the id.

// PlacedSymbol is a symbol with the path of the file it is in.
type PlacedSymbol struct {
	model.Symbol
	Path string
}

// EdgesFrom returns the run's edges of the given kinds that start at one of
// ids, ordered as Edges orders them (source, destination, kind, evidence).
// Definitions read before at the run's current mutation sequence come from
// the per-process cache in adjacency.go.
func (r *Registry) EdgesFrom(ctx context.Context, runID int64, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error) {
	return r.cachedEdges(ctx, adjFrom, edgesFromSQL, runID, ids, kinds)
}

// EdgesInto returns the run's edges of the given kinds that end at one of
// ids, in the same order.
func (r *Registry) EdgesInto(ctx context.Context, runID int64, ids []int64, kinds ...model.EdgeKind) ([]model.Edge, error) {
	return r.cachedEdges(ctx, adjInto, edgesIntoSQL, runID, ids, kinds)
}

// edgesFromSQL and edgesIntoSQL read the edges at one end of a frontier
// (?2, a JSON array of ids) of the given kinds (?3). CROSS JOIN keeps the
// frontier the outer loop, so each id is one probe of idx_edges_src or
// idx_edges_dst, whatever the statistics say about the run.
const (
	edgesFromSQL = `
		SELECT e.id, e.src_id, e.dst_id, e.kind, e.confidence,
		       e.evidence_file, e.evidence_line, e.evidence_col, e.source, COALESCE(e.detail,'')
		  FROM json_each(?2) AS j
		 CROSS JOIN edges e ON e.index_run_id = ?1 AND e.src_id = j.value
		 WHERE e.kind IN (SELECT value FROM json_each(?3))
		 ORDER BY e.src_id, e.dst_id, e.kind, e.evidence_file, e.evidence_line`
	edgesIntoSQL = `
		SELECT e.id, e.src_id, e.dst_id, e.kind, e.confidence,
		       e.evidence_file, e.evidence_line, e.evidence_col, e.source, COALESCE(e.detail,'')
		  FROM json_each(?2) AS j
		 CROSS JOIN edges e ON e.index_run_id = ?1 AND e.dst_id = j.value
		 WHERE e.kind IN (SELECT value FROM json_each(?3))
		 ORDER BY e.src_id, e.dst_id, e.kind, e.evidence_file, e.evidence_line`
)

func (r *Registry) edgesTouching(ctx context.Context, query string, runID int64, ids []int64, kinds []model.EdgeKind) ([]model.Edge, error) {
	if len(ids) == 0 || len(kinds) == 0 {
		return nil, nil
	}
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	kindList, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, query, runID, jsonIDs(ids), string(kindList))
	if err != nil {
		return nil, fmt.Errorf("registry: edges of %d definitions: %w", len(ids), err)
	}
	defer rows.Close()
	var out []model.Edge
	for rows.Next() {
		var e model.Edge
		var kind, conf, src string
		if err := rows.Scan(&e.ID, &e.SrcID, &e.DstID, &kind, &conf,
			&e.Evidence.FilePath, &e.Evidence.Range.Start.Line, &e.Evidence.Range.Start.Col,
			&src, &e.Evidence.Detail); err != nil {
			return nil, fmt.Errorf("registry: edges of %d definitions: scan: %w", len(ids), err)
		}
		e.Kind = model.EdgeKind(kind)
		e.Confidence = model.Confidence(conf)
		e.Evidence.Source = model.SourceType(src)
		e.IndexRunID = runID
		out = append(out, e)
	}
	return out, rows.Err()
}

// EdgeTargets returns the distinct definitions the run's edges of one kind
// point at, in id order: for EXPOSES, the handlers routes are bound to.
func (r *Registry) EdgeTargets(ctx context.Context, runID int64, kind model.EdgeKind) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT dst_id FROM edges
		 WHERE index_run_id = ? AND kind = ?
		 ORDER BY dst_id`, runID, string(kind))
	if err != nil {
		return nil, fmt.Errorf("registry: %s targets: %w", kind, err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("registry: %s targets: scan: %w", kind, err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// PlacedSymbols returns the symbols of ids the run holds (file rows
// excepted, as Symbols leaves them out), each with its file's path, in id
// order. An id the run does not hold is absent.
//
// The run filter is written `+s.index_run_id` so it cannot use an index: the
// ids are probed by primary key (see symbolsByIDsSQL).
func (r *Registry) PlacedSymbols(ctx context.Context, runID int64, ids []int64) ([]PlacedSymbol, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, placedSymbolsByIDSQL, runID, jsonIDs(ids))
	if err != nil {
		return nil, fmt.Errorf("registry: symbols by id: %w", err)
	}
	return scanPlacedSymbols(rows)
}

const placedSymbolsByIDSQL = `
		SELECT s.id, s.file_id, f.path, s.kind, s.name, s.fqn,
		       s.start_line, s.start_col, s.end_line, s.end_col,
		       COALESCE(s.signature,''), COALESCE(s.doc,''), s.exported, s.confidence, s.source,
		       s.param_count
		  FROM json_each(?2) AS j
		 CROSS JOIN symbols s ON s.id = j.value
		  JOIN files f ON f.id = s.file_id
		 WHERE +s.index_run_id = ?1 AND s.kind <> 'file'
		 ORDER BY s.id`

// PlacedSymbolsNamed returns the run's symbols (file rows excepted) named
// exactly name, each with its file's path, in id order.
func (r *Registry) PlacedSymbolsNamed(ctx context.Context, runID int64, name string) ([]PlacedSymbol, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.file_id, f.path, s.kind, s.name, s.fqn,
		       s.start_line, s.start_col, s.end_line, s.end_col,
		       COALESCE(s.signature,''), COALESCE(s.doc,''), s.exported, s.confidence, s.source,
		       s.param_count
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.name = ? AND s.kind <> 'file'
		 ORDER BY s.id`, runID, name)
	if err != nil {
		return nil, fmt.Errorf("registry: symbols named %q: %w", name, err)
	}
	return scanPlacedSymbols(rows)
}

func scanPlacedSymbols(rows *sql.Rows) ([]PlacedSymbol, error) {
	defer rows.Close()
	var out []PlacedSymbol
	for rows.Next() {
		var s PlacedSymbol
		var kind, conf, src string
		var exported, params int
		if err := rows.Scan(&s.ID, &s.FileID, &s.Path, &kind, &s.Name, &s.FQN,
			&s.Range.Start.Line, &s.Range.Start.Col, &s.Range.End.Line, &s.Range.End.Col,
			&s.Signature, &s.Doc, &exported, &conf, &src, &params); err != nil {
			return nil, fmt.Errorf("registry: placed symbols: scan: %w", err)
		}
		s.ParamCount = model.Arity(params)
		s.Kind = model.EntityKind(kind)
		s.Confidence = model.Confidence(conf)
		s.Source = model.SourceType(src)
		s.Exported = exported == 1
		out = append(out, s)
	}
	return out, rows.Err()
}

// ReferencesNamedIn is ReferencesNamed for the files at paths only: the
// references named one of names recorded in those files, ordered by file,
// line and column. Each path is one probe of the run's files and then of
// that file's references.
func (r *Registry) ReferencesNamedIn(ctx context.Context, runID int64, names, paths []string) ([]ReferenceSite, error) {
	if len(names) == 0 || len(paths) == 0 {
		return nil, nil
	}
	nameList, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	pathList, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, referencesNamedInSQL, runID, string(pathList), string(nameList))
	if err != nil {
		return nil, fmt.Errorf("registry: references named in files: %w", err)
	}
	defer rows.Close()
	var out []ReferenceSite
	for rows.Next() {
		var s ReferenceSite
		if err := rows.Scan(&s.File, &s.Name, &s.Receiver, &s.Kind, &s.Line); err != nil {
			return nil, fmt.Errorf("registry: references named in files: scan: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

const referencesNamedInSQL = `
		SELECT f.path, r.name, r.receiver, r.kind, r.start_line
		  FROM json_each(?2) AS p
		 CROSS JOIN files f ON f.index_run_id = ?1 AND f.path = p.value
		 CROSS JOIN symbol_references r ON r.file_id = f.id
		 WHERE r.name IN (SELECT value FROM json_each(?3))
		 ORDER BY f.path, r.start_line, r.start_col`
