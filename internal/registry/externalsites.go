package registry

import (
	"context"
	"fmt"
)

// ReplaceExternalSites makes the external_sites rows of the files in fileIDs
// exactly those in sites (file id to {line, col} pairs): the compiler judged
// these files, so what it said before is replaced, not added to.
func (r *Registry) ReplaceExternalSites(ctx context.Context, fileIDs []int64, sites map[int64][][2]int) error {
	if len(fileIDs) == 0 {
		return nil
	}
	tx, err := r.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("registry: external sites: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	del, err := tx.PrepareContext(ctx, `DELETE FROM external_sites WHERE file_id = ?`)
	if err != nil {
		return fmt.Errorf("registry: external sites: %w", err)
	}
	defer func() { _ = del.Close() }()
	ins, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO external_sites(file_id, line, col) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("registry: external sites: %w", err)
	}
	defer func() { _ = ins.Close() }()
	for _, id := range fileIDs {
		if _, err := del.ExecContext(ctx, id); err != nil {
			return fmt.Errorf("registry: clear external sites: %w", err)
		}
		for _, p := range sites[id] {
			if _, err := ins.ExecContext(ctx, id, p[0], p[1]); err != nil {
				return fmt.Errorf("registry: record external site: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: external sites: %w", err)
	}
	return nil
}

// externalSitesForFile reads the {line, col} positions the compiler proved
// leave the repository, for one file.
func (r *Registry) externalSitesForFile(ctx context.Context, fileID int64) (map[[2]int]struct{}, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT line, col FROM external_sites WHERE file_id = ?`, fileID)
	if err != nil {
		return nil, fmt.Errorf("registry: external sites: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out map[[2]int]struct{}
	for rows.Next() {
		var l, c int
		if err := rows.Scan(&l, &c); err != nil {
			return nil, fmt.Errorf("registry: external sites: scan: %w", err)
		}
		if out == nil {
			out = map[[2]int]struct{}{}
		}
		out[[2]int{l, c}] = struct{}{}
	}
	return out, rows.Err()
}
