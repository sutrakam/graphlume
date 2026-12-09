package store

import "context"

// EdgeEnd is one end of a stored edge: the file it is in and the symbol's
// names there.
type EdgeEnd struct {
	Path     string
	FQN      string
	Name     string
	Language string
}

// Key is the end's stable name across index builds, "path::fqn": row ids
// change from one build to the next, a file path and a fully qualified name do
// not. doctor --drift, doctor --suspect-edges and the accuracy scorer all name
// an end this way, through this method, so the format cannot differ between
// them.
func (e EdgeEnd) Key() string { return e.Path + "::" + e.FQN }

// EdgeRow is one edge of the committed run with both ends named.
type EdgeRow struct {
	Kind       string
	Confidence string
	// Source is the producer of the row as stored; PriorSource is the
	// resolver's source kept when a compiler upgraded the row in place, ""
	// when no upgrade touched it.
	Source      string
	PriorSource string
	Line        int
	Src, Dst    EdgeEnd
}

// CompilerOnly is true for an edge only a compiler indexer produced: no
// resolver claim was ever upgraded into it.
func (r EdgeRow) CompilerOnly() bool { return r.Source == "compiler" && r.PriorSource == "" }

// CommittedEdges reads every edge of the committed index run, ordered by kind
// and then by each end's path and fully qualified name.
func CommittedEdges(ctx context.Context, db contentQuerier) ([]EdgeRow, error) {
	rows, err := db.QueryContext(ctx, `
SELECT e.kind, e.confidence, e.source, e.prior_source, e.evidence_line,
       sf.path, s.fqn, s.name, sf.language, df.path, d.fqn, d.name, df.language
FROM edges_v e
JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
WHERE e.index_run_id = (SELECT id FROM index_runs WHERE committed = 1)
ORDER BY e.kind, sf.path, s.fqn, df.path, d.fqn, e.evidence_line`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []EdgeRow
	for rows.Next() {
		var r EdgeRow
		if err := rows.Scan(&r.Kind, &r.Confidence, &r.Source, &r.PriorSource, &r.Line,
			&r.Src.Path, &r.Src.FQN, &r.Src.Name, &r.Src.Language,
			&r.Dst.Path, &r.Dst.FQN, &r.Dst.Name, &r.Dst.Language); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
