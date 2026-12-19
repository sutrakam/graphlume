package registry

import (
	"context"
	"fmt"
	"strings"
)

// Reads for the deploy-chain pass (pipeline.bindDeployChain).

// UnitKey is the key UnitSymbols uses for a unit of a manifest.
func UnitKey(manifest, name string) string { return manifest + "\x00" + name }

// ChainManifests lists, sorted, the manifests the chain reads.
func (r *Registry) ChainManifests(ctx context.Context, runID int64) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT f.path
		  FROM infra_units u JOIN files f ON f.id = u.file_id
		 WHERE u.index_run_id = ? AND u.format IN ('dockerfile', 'compose', 'workflow', 'gitlab-ci')
		 ORDER BY f.path`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: deploy chain manifests: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RunFilePaths maps every indexed path of the run to its file id.
func (r *Registry) RunFilePaths(ctx context.Context, runID int64) (map[string]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, path FROM files WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: run files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[p] = id
	}
	return out, rows.Err()
}

// UnitSymbols maps UnitKey(manifest, unit name) to the unit's symbol.
func (r *Registry) UnitSymbols(ctx context.Context, runID int64) (map[string]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, u.name, u.symbol_id
		  FROM infra_units u JOIN files f ON f.id = u.file_id
		 WHERE u.index_run_id = ? AND u.symbol_id IS NOT NULL
		 ORDER BY u.id`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: unit symbols: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var p, n string
		var id int64
		if err := rows.Scan(&p, &n, &id); err != nil {
			return nil, err
		}
		if _, dup := out[UnitKey(p, n)]; !dup {
			out[UnitKey(p, n)] = id
		}
	}
	return out, rows.Err()
}

// FilesReferencing lists, sorted, the files of the given languages that hold
// a reference spelled name (an `@Component(...)` decorator is a reference to
// Component).
func (r *Registry) FilesReferencing(ctx context.Context, runID int64, name string, languages []string) ([]string, error) {
	args := []any{runID, name}
	for _, l := range languages {
		args = append(args, l)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT f.path
		  FROM symbol_references sr JOIN files f ON f.id = sr.file_id
		 WHERE sr.index_run_id = ? AND sr.name = ? AND f.language IN (?`+strings.Repeat(",?", len(languages)-1)+`)
		 ORDER BY f.path`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: files referencing %s: %w", name, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
