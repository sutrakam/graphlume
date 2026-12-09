package cli

import (
	"context"
	"database/sql"
	"fmt"
	"io"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/suspect"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// suspectLimit bounds how many candidates doctor --suspect-edges prints.
const suspectLimit = 50

// suspectReport is what doctor --suspect-edges found. Total is how many
// candidates there were; Truncated is true when Suspects holds only the first
// suspectLimit of them, so a reader of --json knows the list is incomplete.
type suspectReport struct {
	Suspects  []suspect.Suspect `json:"suspect_edges"`
	Total     int               `json:"total"`
	Truncated bool              `json:"truncated"`
}

// loadSuspectEdges reads the committed run's edges with the language of both
// ends.
func loadSuspectEdges(ctx context.Context, db *sql.DB) ([]suspect.Edge, error) {
	rows, err := store.CommittedEdges(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make([]suspect.Edge, 0, len(rows))
	for _, r := range rows {
		out = append(out, suspect.Edge{
			Kind: r.Kind, Confidence: r.Confidence, Src: r.Src.Key(), Dst: r.Dst.Key(),
			SrcFile: r.Src.Path, DstFile: r.Dst.Path, SrcLang: r.Src.Language, DstLang: r.Dst.Language, Line: r.Line,
		})
	}
	return out, nil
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
	return rankSuspects(ctx, edges, suspectLimit)
}

func rankSuspects(ctx context.Context, edges []suspect.Edge, limit int) (suspectReport, error) {
	s, total, err := suspect.Rank(ctx, edges, limit)
	return suspectReport{Suspects: s, Total: total, Truncated: total > len(s)}, err
}

func writeSuspectReport(out io.Writer, r suspectReport) {
	if len(r.Suspects) == 0 {
		_, _ = fmt.Fprintln(out, "No suspect edges: no low-confidence edge crosses languages or communities.")
		return
	}
	if r.Truncated {
		_, _ = fmt.Fprintf(out, "INCOMPLETE: the top %d of %d low-confidence edges to review, most suspect first:\n", len(r.Suspects), r.Total)
	} else {
		_, _ = fmt.Fprintf(out, "%d low-confidence edges to review, most suspect first:\n", len(r.Suspects))
	}
	for _, s := range r.Suspects {
		_, _ = fmt.Fprintf(out, "  %s %s -> %s (line %d)\n", s.Edge.Kind, s.Edge.Src, s.Edge.Dst, s.Edge.Line)
		for _, why := range s.Reasons {
			_, _ = fmt.Fprintf(out, "    - %s\n", why)
		}
	}
}
