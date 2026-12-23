package registry

import (
	"context"
	"fmt"
)

// ReplaceExternalSites makes the external_sites rows of the files in fileIDs
// exactly those in sites (file id to {line, col} pairs): the compiler judged
// these files, so what it said before is replaced, not added to.
//
// A file whose rows are already those is not written. The type check after an
// edit judges every file of the packages it loads, and says of nearly all of
// them what it said before: writing them all again was one DELETE per file and
// one INSERT per site, 115,000 statements for a one-file edit on a repository
// of 800 Go files.
//
// The references the resolver had already settled at a written file's sites are
// settled again as it settles one that is proved to leave (settleExternalSQL).
func (r *Registry) ReplaceExternalSites(ctx context.Context, fileIDs []int64, sites map[int64][][2]int) error {
	if len(fileIDs) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: external sites: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// What the files hold now, read in the transaction that replaces it.
	have := make(map[int64]map[[2]int]struct{}, len(fileIDs))
	for _, chunk := range chunkIDs(fileIDs, externalSitesChunk) {
		rows, err := tx.QueryContext(ctx,
			`SELECT file_id, line, col FROM external_sites WHERE file_id IN (SELECT value FROM json_each(?))`, jsonIDs(chunk))
		if err != nil {
			return fmt.Errorf("registry: external sites: %w", err)
		}
		for rows.Next() {
			var id int64
			var l, c int
			if err := rows.Scan(&id, &l, &c); err != nil {
				_ = rows.Close()
				return fmt.Errorf("registry: external sites: scan: %w", err)
			}
			m := have[id]
			if m == nil {
				m = map[[2]int]struct{}{}
				have[id] = m
			}
			m[[2]int{l, c}] = struct{}{}
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("registry: external sites: %w", err)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("registry: external sites: %w", err)
		}
	}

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
	var changed []int64
	for _, id := range fileIDs {
		if sameSites(have[id], sites[id]) {
			continue
		}
		changed = append(changed, id)
		if len(have[id]) > 0 {
			if _, err := del.ExecContext(ctx, id); err != nil {
				return fmt.Errorf("registry: clear external sites: %w", err)
			}
		}
		for _, p := range sites[id] {
			if _, err := ins.ExecContext(ctx, id, p[0], p[1]); err != nil {
				return fmt.Errorf("registry: record external site: %w", err)
			}
		}
	}
	for _, chunk := range chunkIDs(changed, externalSitesChunk) {
		if _, err := tx.ExecContext(ctx, settleExternalSQL, jsonIDs(chunk)); err != nil {
			return fmt.Errorf("registry: settle external calls: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: external sites: %w", err)
	}
	return nil
}

// settleExternalSQL marks the call references at the external sites of a list
// of files unresolved and external, which is what the resolver writes when it
// finds the site recorded (infer.Resolver, ExternalSites). A full build
// resolves before the type check, so without this its references kept the
// guess, a repository method of the same name or an ambiguity between several,
// until the next edit re-resolved the file, and an updated index and a fresh
// one of the same tree disagreed.
//
// The kinds are infer's edgeKindFor's for a call. A pending reference is the
// resolver's to settle, and one the compiler bound is not a guess.
const settleExternalSQL = `
	UPDATE symbol_references SET resolved_symbol_id = NULL, resolution = 'unresolved', external = 1
	 WHERE id IN (
	       SELECT r.id FROM json_each(?) j
	        CROSS JOIN external_sites x ON x.file_id = j.value
	        CROSS JOIN symbol_references r INDEXED BY idx_refs_file_line
	               ON r.file_id = x.file_id AND r.start_line = x.line AND r.start_col = x.col
	        WHERE r.resolution IN ('resolved','ambiguous','unresolved') AND r.resolution_source = ''
	          AND NOT (r.resolution = 'unresolved' AND r.external = 1)
	          AND instr(r.kind, 'call') > 0 AND instr(r.kind, '.capture') = 0)`

// externalSitesChunk is how many file ids one read of external_sites names.
const externalSitesChunk = 2000

// sameSites reports whether want, which may name a position twice, is exactly
// the set have.
func sameSites(have map[[2]int]struct{}, want [][2]int) bool {
	seen := make(map[[2]int]struct{}, len(want))
	for _, p := range want {
		if _, ok := have[p]; !ok {
			return false
		}
		seen[p] = struct{}{}
	}
	return len(seen) == len(have)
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
