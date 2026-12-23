package store

import "testing"

// TestSymbolsFoldIndexMigration: 0048 adds the covering index the fuzzy
// lookup reads a run's folded names through, its down step drops it and
// loses nothing, and the fuzzy candidate read plans on it without touching
// the table.
func TestSymbolsFoldIndexMigration(t *testing.T) {
	checkIndexMigration(t, "symbols_fold_index", "idx_symbols_fold",
		`SELECT DISTINCT s.name, s.name_fold FROM symbols s WHERE s.index_run_id = ? AND s.kind <> 'file'`,
		"COVERING INDEX idx_symbols_fold")
}
