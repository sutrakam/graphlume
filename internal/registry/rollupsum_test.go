package registry

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// rollupRows is every rollup and summary row of the run, readable, sorted.
func (d *depRun) rollupRows() []string {
	d.t.Helper()
	rows, err := d.db.QueryContext(context.Background(), `
		SELECT 'file_edges ' || src_file_id || ' ' || dst_file_id || ' ' || kind || ' ' || confidence || ' ' || n
		  FROM file_edges WHERE index_run_id = ?1
		UNION ALL
		SELECT 'dir ' || src_dir || ' ' || dst_dir || ' ' || rank_all || ' ' || rank_nontest
		  FROM dep_dir_edges WHERE index_run_id = ?1
		UNION ALL
		SELECT 'fanout ' || src_id || ' ' || n_low || ' ' || n_medium || ' ' || n_high || ' ' || n_exact
		  FROM dep_symbol_fanout WHERE index_run_id = ?1
		UNION ALL
		SELECT 'out ' || file_id || ' ' || hex(edges) FROM dep_file_out WHERE index_run_id = ?1
		UNION ALL
		SELECT 'symbols ' || file_id || ' ' || n FROM file_symbols WHERE index_run_id = ?1`, d.run)
	if err != nil {
		d.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			d.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		d.t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// The full sum writes only the rows that differ: over rows that are wrong,
// missing or left over it leaves exactly what a sum into empty tables does.
func TestTheFullSumRepairsEveryRowItWrites(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	want := d.rollupRows()
	for _, table := range []string{"file_edges", "dep_dir_edges", "dep_symbol_fanout", "dep_file_out", "file_symbols"} {
		if _, err := d.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE index_run_id = ?`, d.run); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.r.RefreshFileRollup(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if got := d.rollupRows(); !reflect.DeepEqual(got, want) {
		t.Fatalf("summed into empty tables:\n%s\nsummed at commit:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	lone, solo, core := d.file["lone/a.go"], d.file["solo/b.go"], d.file["core/c.go"]
	for _, stmt := range []string{
		// A wrong count, a pair no edge makes, a missing pair.
		`UPDATE file_edges SET n = n + 5 WHERE index_run_id = ?1 AND src_file_id = ?2`,
		`INSERT INTO file_edges (index_run_id, src_file_id, dst_file_id, kind, confidence, n) VALUES (?1, ?3, ?2, 'CALLS', 'low', 9)`,
		`DELETE FROM file_edges WHERE index_run_id = ?1 AND src_file_id = ?4`,
		`UPDATE dep_dir_edges SET rank_all = 1 WHERE index_run_id = ?1`,
		`INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest) VALUES (?1, 'x', 'y', 2, 2)`,
		`UPDATE dep_symbol_fanout SET n_low = n_low + 1 WHERE index_run_id = ?1`,
		`DELETE FROM dep_file_out WHERE index_run_id = ?1 AND file_id = ?4`,
		`UPDATE dep_file_out SET edges = x'00' WHERE index_run_id = ?1 AND file_id = ?2`,
	} {
		if _, err := d.db.ExecContext(ctx, stmt, d.run, lone, solo, core); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := d.r.RefreshFileRollup(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if got := d.rollupRows(); !reflect.DeepEqual(got, want) {
		t.Fatalf("summed over damaged rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	d.assertMatchesTheEdges("after the repairing sum")

	// file_edges is the grouping SQL makes of the edges.
	var differ int
	if err := d.db.QueryRowContext(ctx, `
		WITH live AS (
		  SELECT s.file_id AS sf, d.file_id AS df, e.kind, e.confidence, count(*) AS n
		    FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		   WHERE e.index_run_id = ?1 AND s.file_id <> d.file_id
		   GROUP BY 1, 2, 3, 4),
		     kept AS (SELECT src_file_id, dst_file_id, kind, confidence, n FROM file_edges WHERE index_run_id = ?1)
		SELECT (SELECT count(*) FROM (SELECT * FROM live EXCEPT SELECT * FROM kept))
		     + (SELECT count(*) FROM (SELECT * FROM kept EXCEPT SELECT * FROM live))`, d.run).Scan(&differ); err != nil {
		t.Fatal(err)
	}
	if differ != 0 {
		t.Fatalf("%d file_edges rows differ from the live grouping", differ)
	}
}
