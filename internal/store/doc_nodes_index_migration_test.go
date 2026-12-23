package store

import "testing"

// TestDocNodesIndexMigration: 0049 adds the partial index the document link
// pass reads a run's operation and decision nodes through, its down step
// drops it and loses nothing, and the read plans on it.
func TestDocNodesIndexMigration(t *testing.T) {
	checkIndexMigration(t, "doc_nodes_index", "idx_symbols_doc_nodes",
		`SELECT s.id FROM symbols s WHERE s.index_run_id = ? AND s.kind IN ('operation', 'decision')`,
		"idx_symbols_doc_nodes")
}
