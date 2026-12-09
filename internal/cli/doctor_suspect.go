package cli

import (
	"context"
	"database/sql"
	"fmt"
	"io"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/suspect"
)

// suspectLimit bounds how many candidates doctor --suspect-edges prints.
const suspectLimit = 50

type suspectReport struct {
	Suspects []suspect.Suspect `json:"suspect_edges"`
}

// loadSuspectEdges reads the committed run's edges with the language of both
// ends.
func loadSuspectEdges(ctx context.Context, db *sql.DB) ([]suspect.Edge, error) {
	rows, err := db.QueryContext(ctx, `
SELECT e.kind, e.confidence, sf.path || '::' || s.fqn, df.path || '::' || d.fqn,
       sf.path, df.path, sf.language, df.language, e.evidence_line
FROM edges e
JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
WHERE e.index_run_id = (SELECT id FROM index_runs WHERE committed = 1)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []suspect.Edge
	for rows.Next() {
		var e suspect.Edge
		if err := rows.Scan(&e.Kind, &e.Confidence, &e.Src, &e.Dst, &e.SrcFile, &e.DstFile, &e.SrcLang, &e.DstLang, &e.Line); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func auditSuspectEdges(ctx context.Context, dbPath string) (suspectReport, error) {
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return suspectReport{}, fmt.Errorf("open index: %w", err)
	}
	defer func() { _ = db.Close() }()
	edges, err := loadSuspectEdges(ctx, db.DB)
	if err != nil {
		return suspectReport{}, err
	}
	s, err := suspect.Rank(ctx, edges, suspectLimit)
	return suspectReport{Suspects: s}, err
}

func writeSuspectReport(out io.Writer, r suspectReport) {
	if len(r.Suspects) == 0 {
		_, _ = fmt.Fprintln(out, "No suspect edges: no low-confidence edge crosses languages or communities.")
		return
	}
	_, _ = fmt.Fprintf(out, "%d low-confidence edges to review, most suspect first:\n", len(r.Suspects))
	for _, s := range r.Suspects {
		_, _ = fmt.Fprintf(out, "  %s %s -> %s (line %d)\n", s.Edge.Kind, s.Edge.Src, s.Edge.Dst, s.Edge.Line)
		for _, why := range s.Reasons {
			_, _ = fmt.Fprintf(out, "    - %s\n", why)
		}
	}
}
