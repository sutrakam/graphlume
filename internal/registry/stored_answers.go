package registry

import (
	"context"
	"fmt"
	"sort"

	"github.com/sutrakam/graphlume/pkg/model"
)

// StoredAnswers is what the run holds for the references of one file that a
// reset would take back: their outcomes, and the edges the resolver wrote for
// them.
type StoredAnswers struct {
	// Outcomes is keyed by reference.
	Outcomes map[int64]RefOutcome
	Edges    []model.Edge
	// Held is every edge evidenced in the file, those a reset would leave
	// (a compiler's) among them. The table keeps the first edge of a key, so
	// resolution writes nothing where one of these stands.
	Held map[AnswerKey]bool
	// Undecided is true when a reference has no outcome, or one that carries a
	// record a reset clears and resolution does not write back.
	Undecided bool
}

// AnswerKey is what makes two edges evidenced in one file the same row
// (edges_identity).
type AnswerKey struct {
	Src, Dst int64
	Kind     model.EdgeKind
	Line     int
}

// EachFilePageWithAnswers hands fn the given files a page at a time, each with
// every reference a reset would make pending (all but the ones a compiler
// decided) as if it had been reset, and with what is stored for them now.
// Nothing is written. A file holding no such reference is not handed over.
func (r *Registry) EachFilePageWithAnswers(ctx context.Context, runID int64, ids []int64, pageSize int,
	fn func([]FileRefs, map[int64]StoredAnswers) error) error {
	sorted := append([]int64(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	for start := 0; start < len(sorted); start += pageSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := sorted[start:min(start+pageSize, len(sorted))]
		files, err := r.fileRows(ctx, runID, chunk)
		if err != nil {
			return err
		}
		loaded, err := r.loadFilePageOf(ctx, files, resettableRefs)
		if err != nil {
			return err
		}
		page := loaded[:0]
		for _, fr := range loaded {
			if len(fr.Refs) > 0 {
				page = append(page, fr)
			}
		}
		stored := make(map[int64]StoredAnswers, len(page))
		for _, fr := range page {
			a, err := r.storedOutcomes(ctx, fr.FileID)
			if err != nil {
				return err
			}
			if a.Edges, err = r.resolverEdgesOf(ctx, runID, fr); err != nil {
				return err
			}
			if a.Held, err = r.edgeKeysOf(ctx, runID, fr.FileID); err != nil {
				return err
			}
			stored[fr.FileID] = a
		}
		if err := fn(page, stored); err != nil {
			return err
		}
	}
	return nil
}

func (r *Registry) fileRows(ctx context.Context, runID int64, ids []int64) ([]fileRow, error) {
	args := make([]any, 0, len(ids)+1)
	args = append(args, runID)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, path, language FROM files
		 WHERE index_run_id = ? AND id IN (`+placeholders(len(ids))+`) ORDER BY path`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: stored answers: files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []fileRow
	for rows.Next() {
		var f fileRow
		if err := rows.Scan(&f.id, &f.path, &f.language); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r *Registry) storedOutcomes(ctx context.Context, fileID int64) (StoredAnswers, error) {
	a := StoredAnswers{Outcomes: map[int64]RefOutcome{}}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, COALESCE(resolved_symbol_id, 0), resolution, external,
		       resolution = 'pending' OR resolution_source <> '' OR prior_resolution <> ''
		  FROM symbol_references WHERE file_id = ? AND `+string(resettableRefs), fileID)
	if err != nil {
		return a, fmt.Errorf("registry: stored answers: outcomes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o RefOutcome
		var undecided bool
		if err := rows.Scan(&o.RefID, &o.SymbolID, &o.Resolution, &o.External, &undecided); err != nil {
			return a, err
		}
		a.Undecided = a.Undecided || undecided
		a.Outcomes[o.RefID] = o
	}
	return a, rows.Err()
}

// resolverEdgesOf reads the edges resetResolutions would delete for one file.
func (r *Registry) resolverEdgesOf(ctx context.Context, runID int64, fr FileRefs) ([]model.Edge, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT src_id, dst_id, kind, confidence, evidence_line, evidence_col, source, detail
		  FROM edges_v WHERE id IN (`+resolverEdgeIDsSQL(1)+`)`, runID, fr.FileID, runID, fr.FileID)
	if err != nil {
		return nil, fmt.Errorf("registry: stored answers: edges: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []model.Edge
	for rows.Next() {
		var e model.Edge
		e.Evidence.FilePath = fr.Path
		if err := rows.Scan(&e.SrcID, &e.DstID, &e.Kind, &e.Confidence, &e.Evidence.Range.Start.Line,
			&e.Evidence.Range.Start.Col, &e.Evidence.Source, &e.Evidence.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// edgeKeysOf reads the keys of the edges evidenced in one file.
func (r *Registry) edgeKeysOf(ctx context.Context, runID, fileID int64) (map[AnswerKey]bool, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, e.dst_id, k.name, e.evidence_line
		  FROM edges e INDEXED BY idx_edges_evidence
		  JOIN edge_kinds k ON k.id = e.kind_id
		 WHERE e.evidence_file_id = ? AND e.index_run_id = ?`, fileID, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: stored answers: edge keys: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[AnswerKey]bool{}
	for rows.Next() {
		var k AnswerKey
		if err := rows.Scan(&k.Src, &k.Dst, &k.Kind, &k.Line); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}
