package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TierOverride sets the tier of the resolver's edges for one language and
// rule. It mirrors calibration.Override; the registry does not import the
// table so the table can be built from registry reads.
type TierOverride struct{ Language, Reason, Tier string }

// ApplyCalibration rewrites the tier of the resolver's own CALLS and
// INSTANTIATES edges in a run to the calibrated tier of their (language,
// rule). Compiler edges, and resolver edges a compiler already upgraded
// (prior_source <> ”), are left alone: calibration describes the heuristic,
// and a compiler fact outranks it. Returns the number of edges changed.
func (r *Registry) ApplyCalibration(ctx context.Context, runID int64, overrides []TierOverride) (int64, error) {
	return r.ApplyCalibrationBy(ctx, runID, overrides, nil)
}

// ApplyCalibrationBy is ApplyCalibration for reasons that name a rule rather
// than the exact edges.detail text: classify maps a stored detail to its rule's
// name (nil means the detail itself), and an override applies to every detail
// that classifies to its Reason.
func (r *Registry) ApplyCalibrationBy(ctx context.Context, runID int64, overrides []TierOverride, classify func(detail string) string) (int64, error) {
	var changed int64
	var byRule map[string][]any
	if classify != nil {
		rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT COALESCE(detail, '') FROM edges_v WHERE index_run_id = ? AND kind IN ('CALLS', 'INSTANTIATES')`, runID)
		if err != nil {
			return 0, fmt.Errorf("registry: calibration details of run %d: %w", runID, err)
		}
		byRule = map[string][]any{}
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err != nil {
				_ = rows.Close()
				return 0, fmt.Errorf("registry: calibration details of run %d: %w", runID, err)
			}
			k := classify(d)
			byRule[k] = append(byRule[k], d)
		}
		if err := rows.Close(); err != nil {
			return 0, err
		}
	}
	for _, o := range overrides {
		if o.Tier != "high" && o.Tier != "medium" && o.Tier != "low" {
			return changed, fmt.Errorf("registry: calibration tier %q for %s/%s: a heuristic edge is high, medium or low", o.Tier, o.Language, o.Reason)
		}
		details := []any{o.Reason}
		if classify != nil {
			details = byRule[o.Reason]
		}
		for start := 0; start < len(details); start += 400 {
			chunk := details[start:min(start+400, len(details))]
			args := append([]any{o.Tier, runID}, chunk...)
			args = append(args, o.Tier, runID, o.Language)
			res, err := r.db.Writer().ExecContext(ctx, `
			UPDATE edges SET confidence = ?
			 WHERE index_run_id = ?
			   AND source_id = `+store.SourceID("'source_code'")+` AND prior_source = ''
			   AND kind_id IN (SELECT id FROM edge_kinds WHERE name IN ('CALLS', 'INSTANTIATES'))
			   AND COALESCE(detail, '') IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)
			   AND confidence <> ?
			   AND evidence_file_id IN (SELECT id FROM files WHERE index_run_id = ? AND language = ?)`, args...)
			if err != nil {
				return changed, fmt.Errorf("registry: apply calibration %s/%s: %w", o.Language, o.Reason, err)
			}
			n, _ := res.RowsAffected()
			changed += n
		}
	}
	return changed, nil
}
