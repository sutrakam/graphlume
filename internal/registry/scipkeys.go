package registry

import (
	"context"
	"encoding/json"
	"fmt"
)

// SCIPKey pairs a compiler's symbol string with the repository definition a
// fresh document joined it to.
type SCIPKey struct {
	Symbol   string
	SymbolID int64
}

// RecordSCIPKeys stores, for each pair, the definition's file and stable key.
// A definition with no stable key (written before keys existed and not yet
// backfilled, or derived) is skipped, and a pair already stored as it would
// be written is left alone: a type check after an edit records every
// definition of the packages it loads, nearly all of them unchanged.
func (r *Registry) RecordSCIPKeys(ctx context.Context, runID int64, keys []SCIPKey) error {
	if len(keys) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: record scip keys: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// One statement per chunk, the pairs in order, so that of two pairs for
	// one symbol the later still wins, as it did written one at a time.
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO scip_symbol_keys (index_run_id, scip_symbol, path, stable_key)
		SELECT ?1, j.value ->> 0, f.path, s.stable_key
		  FROM json_each(?2) AS j
		  JOIN symbols s ON s.id = j.value ->> 1
		  JOIN files f ON f.id = s.file_id
		 WHERE s.stable_key IS NOT NULL
		 ORDER BY j.key
		ON CONFLICT (index_run_id, scip_symbol) DO UPDATE SET path = excluded.path, stable_key = excluded.stable_key
		 WHERE path IS NOT excluded.path OR stable_key IS NOT excluded.stable_key`)
	if err != nil {
		return fmt.Errorf("registry: record scip keys: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for len(keys) > 0 {
		n := min(len(keys), scipKeysChunk)
		pairs := make([][2]any, n)
		for i, k := range keys[:n] {
			pairs[i] = [2]any{k.Symbol, k.SymbolID}
		}
		keys = keys[n:]
		list, err := json.Marshal(pairs)
		if err != nil {
			return fmt.Errorf("registry: record scip keys: %w", err)
		}
		if _, err := stmt.ExecContext(ctx, runID, string(list)); err != nil {
			return fmt.Errorf("registry: record scip keys: %w", err)
		}
	}
	return tx.Commit()
}

// scipKeysChunk is how many pairs one statement of RecordSCIPKeys carries.
const scipKeysChunk = 2000

// SCIPKeyLookup maps each recorded compiler symbol to the definition that now
// holds its stable key in the run.
func (r *Registry) SCIPKeyLookup(ctx context.Context, runID int64) (map[string]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT k.scip_symbol, s.id FROM scip_symbol_keys k
		  JOIN files f ON f.index_run_id = k.index_run_id AND f.path = k.path
		  JOIN symbols s ON s.file_id = f.id AND s.stable_key = k.stable_key
		 WHERE k.index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: scip key lookup: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var sym string
		var id int64
		if err := rows.Scan(&sym, &id); err != nil {
			return nil, err
		}
		out[sym] = id
	}
	return out, rows.Err()
}
