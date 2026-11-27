package registry

import (
	"context"
	"fmt"
)

// ConfigKeysReadWithin returns the configuration key names that code in
// within reads, a file or a directory the way EdgeFilter.Within reads it
// ("services/billing/"), most-read first and then by name. Empty within is
// the whole run. Only names: config_usages has no value column.
//
// A key a configuration file declares and no code reads is not listed: the
// question this answers is which settings the code depends on.
func (r *Registry) ConfigKeysReadWithin(ctx context.Context, runID int64, within string) ([]string, error) {
	where, wargs := withinColumnSQL("f.path", within)
	rows, err := r.db.QueryContext(ctx, `
		SELECT u.key_name, COUNT(*)
		  FROM config_usages u JOIN files f ON f.id = u.file_id
		 WHERE u.index_run_id = ?`+where+`
		 GROUP BY u.key_name
		 ORDER BY COUNT(*) DESC, u.key_name`, append([]any{runID}, wargs...)...)
	if err != nil {
		return nil, fmt.Errorf("registry: configuration keys read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}
