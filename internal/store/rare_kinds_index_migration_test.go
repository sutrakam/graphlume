package store

import "testing"

// TestRareKindsIndexMigration: 0050 adds the partial index the end-of-resolve
// passes read a run's endpoints, events, tables and packages through, its
// down step drops it and loses nothing, and such a read plans on it.
func TestRareKindsIndexMigration(t *testing.T) {
	checkIndexMigration(t, "rare_kinds_index", "idx_symbols_rare_kinds",
		`SELECT s.id FROM symbols s WHERE s.index_run_id = ? AND s.kind = 'endpoint' AND s.kind IN ('endpoint', 'event', 'table', 'package')`,
		"idx_symbols_rare_kinds")
}
