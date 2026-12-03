package registry

import (
	"context"
	"fmt"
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
	var changed int64
	for _, o := range overrides {
		if o.Tier != "high" && o.Tier != "medium" && o.Tier != "low" {
			return changed, fmt.Errorf("registry: calibration tier %q for %s/%s: a heuristic edge is high, medium or low", o.Tier, o.Language, o.Reason)
		}
		res, err := r.db.ExecContext(ctx, `
			UPDATE edges SET confidence = ?
			 WHERE index_run_id = ?
			   AND source = 'source_code' AND prior_source = ''
			   AND kind IN ('CALLS', 'INSTANTIATES')
			   AND COALESCE(detail, '') = ?
			   AND confidence <> ?
			   AND evidence_file IN (SELECT path FROM files WHERE index_run_id = ? AND language = ?)`,
			o.Tier, runID, o.Reason, o.Tier, runID, o.Language)
		if err != nil {
			return changed, fmt.Errorf("registry: apply calibration %s/%s: %w", o.Language, o.Reason, err)
		}
		n, _ := res.RowsAffected()
		changed += n
	}
	return changed, nil
}
