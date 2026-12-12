package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// A writer killed between its writes and its rollup update leaves the files it
// touched recorded in file_rollup_dirty, and their rollup rows behind the
// edges and symbols. That is work queued for the next update, not damage:
// doctor --verify-index passes. The same disagreement with nothing queued is
// still a failure (audit 10).
func TestDoctorCountsAQueuedRollupAsPending(t *testing.T) {
	parallelTest(t)
	root, dbPath := builtProject(t)
	ctx := context.Background()
	exec := func(q string) {
		t.Helper()
		db, err := store.Open(ctx, store.Options{Path: dbPath})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := db.ExecWrite(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// One file's symbol count drifts, as a killed pass leaves it.
	exec(`UPDATE file_symbols SET n = n + 1
	       WHERE file_id = (SELECT MIN(file_id) FROM file_symbols)`)
	out, err := run(t, root, "doctor", "--verify-index")
	if err == nil || !strings.Contains(out, "stale file rollup") {
		t.Fatalf("a rollup row that disagrees with nothing queued passed doctor:\n%s", out)
	}
	exec(`INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
	      SELECT index_run_id, file_id FROM file_symbols WHERE file_id = (SELECT MIN(file_id) FROM file_symbols)`)
	if out, err := run(t, root, "doctor", "--verify-index"); err != nil {
		t.Fatalf("a rollup row queued for the next update failed doctor: %v\n%s", err, out)
	}
}
