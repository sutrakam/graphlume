package registry

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// RunCapture returns the families (index.capture) the run's rows were
// extracted under, and all = true when every family was kept: the default,
// and every run written before the setting was recorded.
func (r *Registry) RunCapture(ctx context.Context, runID int64) (kept []string, all bool, err error) {
	var v sql.NullString
	if err := r.db.QueryRowContext(ctx, `SELECT capture FROM index_runs WHERE id = ?`, runID).Scan(&v); err != nil {
		return nil, false, fmt.Errorf("registry: run capture: %w", err)
	}
	if !v.Valid {
		return nil, true, nil
	}
	if v.String == "" {
		return []string{}, false, nil
	}
	return strings.Split(v.String, ","), false, nil
}

// SetRunCapture records the families the run's rows are extracted under: all
// for every family, kept otherwise.
func (r *Registry) SetRunCapture(ctx context.Context, runID int64, kept []string, all bool) error {
	var v any
	if !all {
		k := slices.Clone(kept)
		slices.Sort(k)
		v = strings.Join(slices.Compact(k), ",")
	}
	if _, err := r.db.Writer().ExecContext(ctx, `UPDATE index_runs SET capture = ? WHERE id = ?`, v, runID); err != nil {
		return fmt.Errorf("registry: record run capture: %w", err)
	}
	return nil
}
