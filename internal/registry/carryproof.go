package registry

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// CarryCandidate is one compiler edge of an earlier run that a rebuild may
// carry over: where it was written and what it joined, by path and kind so the
// rebuilt run's own symbols can be found again.
type CarryCandidate struct {
	Kind         model.EdgeKind
	SrcID, DstID int64
	EvidenceFile string
	Line, Col    int
	SrcPath      string
	SrcKind      model.EntityKind
	DstPath      string
}

// CarryCandidates lists the compiler edges of run runID written under detail
// (carried or not) whose evidence is in one of evidence, or whose target is in
// a file of targets: the edges a type check that could not parse those files
// could not re-judge. The order is stable.
func (r *Registry) CarryCandidates(ctx context.Context, runID int64, detail string, evidence, targets []string) ([]CarryCandidate, error) {
	if len(evidence) == 0 && len(targets) == 0 {
		return nil, nil
	}
	ej, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	tj, err := json.Marshal(targets)
	if err != nil {
		return nil, err
	}
	args := append([]any{runID}, detailArgs(detail)...)
	args = append(args, string(ej), string(tj))
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.kind, e.src_id, e.dst_id, e.evidence_file, e.evidence_line, e.evidence_col, sf.path, s.kind, df.path
		  FROM edges_v e
		  JOIN symbols s  ON s.id = e.src_id
		  JOIN files sf   ON sf.id = s.file_id
		  JOIN symbols d  ON d.id = e.dst_id
		  JOIN files df   ON df.id = d.file_id
		 WHERE e.index_run_id = ? AND e.source = 'compiler' AND `+detailIs("e.detail")+`
		   AND (e.evidence_file IN (SELECT value FROM json_each(?))
		        OR df.path IN (SELECT value FROM json_each(?)))
		 ORDER BY e.evidence_file, e.evidence_line, e.evidence_col, e.kind, sf.path, s.start_line, df.path, d.start_line`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: carry candidates: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []CarryCandidate
	for rows.Next() {
		var c CarryCandidate
		var kind, skind string
		if err := rows.Scan(&kind, &c.SrcID, &c.DstID, &c.EvidenceFile, &c.Line, &c.Col, &c.SrcPath, &skind, &c.DstPath); err != nil {
			return nil, fmt.Errorf("registry: carry candidates: scan: %w", err)
		}
		c.Kind, c.SrcKind = model.EdgeKind(kind), model.EntityKind(skind)
		out = append(out, c)
	}
	return out, rows.Err()
}

// SymbolsOfFiles lists the symbols (never a file's synthetic caller) of run
// runID defined in the files at paths, ordered by path then position, with the
// path of each one's file.
func (r *Registry) SymbolsOfFiles(ctx context.Context, runID int64, paths []string) ([]model.Symbol, map[int64]string, error) {
	if len(paths) == 0 {
		return nil, nil, nil
	}
	pj, err := json.Marshal(paths)
	if err != nil {
		return nil, nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.file_id, f.path, s.kind, s.name, s.fqn,
		       s.start_line, s.start_col, s.end_line, s.end_col, COALESCE(s.signature,''), s.param_count
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind <> 'file'
		   AND f.path IN (SELECT value FROM json_each(?))
		 ORDER BY f.path, s.start_line, s.fqn`, runID, string(pj))
	if err != nil {
		return nil, nil, fmt.Errorf("registry: symbols of files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []model.Symbol
	pathOf := map[int64]string{}
	for rows.Next() {
		var s model.Symbol
		var kind, path string
		var params int
		if err := rows.Scan(&s.ID, &s.FileID, &path, &kind, &s.Name, &s.FQN,
			&s.Range.Start.Line, &s.Range.Start.Col, &s.Range.End.Line, &s.Range.End.Col, &s.Signature, &params); err != nil {
			return nil, nil, fmt.Errorf("registry: symbols of files: scan: %w", err)
		}
		s.Kind, s.ParamCount = model.EntityKind(kind), model.Arity(params)
		out = append(out, s)
		pathOf[s.ID] = path
	}
	return out, pathOf, rows.Err()
}
