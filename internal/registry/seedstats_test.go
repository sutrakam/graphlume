package registry

import (
	"context"
	"strings"
	"testing"
)

// writePathLookups are the point lookups the write path and the resolver make
// while a run is still filling. Each must plan as a seek.
var writePathLookups = map[string]string{
	"incoming sorted":      `SELECT src_id FROM edges_v WHERE index_run_id = ? AND dst_id = ? ORDER BY src_id`,
	"incoming by conf":     `SELECT src_id FROM edges_v WHERE index_run_id = ? AND dst_id = ? AND confidence IN (?, ?)`,
	"outgoing by conf":     `SELECT dst_id FROM edges_v WHERE index_run_id = ? AND src_id = ? AND confidence = ?`,
	"symbols by file":      `SELECT id FROM symbols WHERE file_id = ? AND name = ?`,
	"symbols by name":      `SELECT id FROM symbols WHERE index_run_id = ? AND name = ?`,
	"symbols by fqn":       `SELECT id FROM symbols WHERE index_run_id = ? AND fqn = ?`,
	"edges out of symbol":  `SELECT dst_id FROM edges_v WHERE src_id = ? AND kind = ? AND index_run_id = ?`,
	"edges into symbol":    `SELECT src_id FROM edges_v WHERE dst_id = ? AND kind = ? AND index_run_id = ?`,
	"references by name":   `SELECT id FROM symbol_references WHERE index_run_id = ? AND name = ?`,
	"references by status": `SELECT id FROM symbol_references WHERE index_run_id = ? AND resolution = ?`,
	"file by path":         `SELECT id FROM files WHERE index_run_id = ? AND path = ?`,
}

func planOf(t *testing.T, r *Registry, q string, nargs int) string {
	t.Helper()
	args := make([]any, nargs)
	for i := range args {
		args[i] = 1
	}
	rows, err := r.db.QueryContext(context.Background(), `EXPLAIN QUERY PLAN `+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		b.WriteString(detail + "\n")
	}
	return b.String()
}

// TestBulkWritePlansSeek: on an index that is empty and about to fill, the
// write-path lookups plan as index seeks once the planner statistics have been
// seeded for the expected file count.
func TestBulkWritePlansSeek(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	// The failure being fixed: statistics measured when the graph held a
	// couple of rows, then a run that fills it.
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	files, edges := sampleContent()
	writeContent(t, r, run.ID, files, edges)
	if err := r.Analyze(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.SeedPlannerStats(ctx, 20000); err != nil {
		t.Fatal(err)
	}
	for name, q := range writePathLookups {
		plan := planOf(t, r, q, strings.Count(q, "?"))
		if strings.Contains(plan, "SCAN") {
			t.Errorf("%s plans a scan:\n%s", name, plan)
		}
	}
}

func TestSeedPlannerStatsScalesWithFileCount(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	rowsOf := func(n int) int64 {
		if err := r.SeedPlannerStats(ctx, n); err != nil {
			t.Fatal(err)
		}
		var v int64
		if err := r.db.QueryRowContext(ctx, `SELECT CAST(substr(stat, 1, instr(stat||' ', ' ')-1) AS INTEGER) FROM sqlite_stat1 WHERE tbl='symbols' AND idx='idx_symbols_name'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	small, big := rowsOf(100), rowsOf(10000)
	if big <= small*50 {
		t.Fatalf("symbol row estimate did not scale: %d files -> %d, %d files -> %d", 100, small, 10000, big)
	}
}

func TestSeedPlannerStatsIgnoresNonPositive(t *testing.T) {
	r, _ := newTestRegistry(t)
	if err := r.SeedPlannerStats(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
}
