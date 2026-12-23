package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// oldEdgeColumns is the shape `edges` had before 0031 (gap K5): what the
// graph tool's SQL and the docs were written against, and what edges_v keeps.
var oldEdgeColumns = []string{
	"id", "index_run_id", "src_id", "dst_id", "kind", "confidence",
	"evidence_file", "evidence_line", "evidence_col", "source", "detail",
	"prior_confidence", "prior_source", "prior_detail",
}

// edgesAt opens an in-memory index migrated up to version max (0 for the
// latest) holding one run, two files and three symbols.
func edgesAt(t *testing.T, max int) *DB {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if max > 0 {
		onlyMigrations(t, max)
	}
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'pkg/a.go', 'go', 'h1')`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(2, 1, 'pkg/b.go', 'go', 'h2')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(1,1,1,'function','A','p.A','high','tree-sitter')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(2,1,2,'function','B','p.B','high','tree-sitter')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(3,1,2,'function','C','p.C','high','tree-sitter')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// edgeRows reads every row of table (edges before 0031, edges_v after) in id
// order, each as one string.
func edgeRows(t *testing.T, db *DB, table string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT * FROM `+table+` ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cols, oldEdgeColumns) {
		t.Fatalf("SELECT * FROM %s columns\n got: %v\nwant: %v", table, cols, oldEdgeColumns)
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for i, v := range vals {
			if b2, ok := v.([]byte); ok {
				v = string(b2)
			}
			fmt.Fprintf(&b, "%s=%v ", cols[i], v)
		}
		out = append(out, b.String())
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestEdgesViewMatchesOldShape: an index written before 0031 is migrated to
// integer kind, source and evidence-file columns, and SELECT * FROM edges_v
// answers exactly what SELECT * FROM edges answered before, column names and
// order included. The view also accepts writes in the old shape.
func TestEdgesViewMatchesOldShape(t *testing.T) {
	ctx := context.Background()
	db := edgesAt(t, 30)
	for _, q := range []string{
		`INSERT INTO edges(id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source, detail)
		 VALUES(1, 1, 1, 2, 'CALLS', 'exact', 'pkg/a.go', 4, 2, 'compiler', NULL)`,
		`INSERT INTO edges(id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source, detail, prior_confidence, prior_source, prior_detail)
		 VALUES(2, 1, 1, 3, 'CALLS', 'exact', 'pkg/a.go', 5, 1, 'compiler', 'proved', 'medium', 'source_code', 'guessed')`,
		`INSERT INTO edges(id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		 VALUES(3, 1, 2, 3, 'REFERENCES', 'low', '', 0, 0, 'inferred')`,
		// Evidence in a file the run does not hold: kept as a path.
		`INSERT INTO edges(id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		 VALUES(4, 1, 3, 1, 'CONFIGURED_BY', 'medium', 'deploy/app.yaml', 9, 0, 'config')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	before := edgeRows(t, db, "edges")

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	after := edgeRows(t, db, "edges_v")
	if !slices.Equal(after, before) {
		t.Fatalf("edges_v after the migration\n got: %q\nwant: %q", after, before)
	}

	// The stored row holds ids, not the text.
	var kindID, sourceID, fileID any
	if err := db.QueryRowContext(ctx, `SELECT kind_id, source_id, evidence_file_id FROM edges WHERE id = 1`).Scan(&kindID, &sourceID, &fileID); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(fileID) != "1" || fmt.Sprint(sourceID) != "1" {
		t.Errorf("edge 1 stores kind %v, source %v, file %v; want source 1 (compiler) and file 1", kindID, sourceID, fileID)
	}

	// A write in the old shape lands, new names included, and dedupes on the
	// old key: the same relationship at the same place is one row.
	for i := 0; i < 2; i++ {
		if _, err := db.ExecContext(ctx, `
			INSERT OR IGNORE INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
			VALUES(1, 2, 1, 'NEW_KIND', 'high', 'pkg/b.go', 7, 3, 'new_source')`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT OR IGNORE INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
			VALUES(1, 2, 1, 'NEW_KIND', 'high', '', 0, 0, 'new_source')`); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM edges_v WHERE kind = 'NEW_KIND' AND source = 'new_source' AND evidence_file IN ('pkg/b.go', '')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d NEW_KIND edges after writing two twice, want 2", n)
	}
	if _, err := db.ExecContext(ctx, `UPDATE edges_v SET confidence = 'medium', source = 'source_code' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var conf, src string
	if err := db.QueryRowContext(ctx, `SELECT confidence, source FROM edges_v WHERE id = 1`).Scan(&conf, &src); err != nil {
		t.Fatal(err)
	}
	if conf != "medium" || src != "source_code" {
		t.Errorf("edge 1 after an update through the view: %s/%s, want medium/source_code", conf, src)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM edges_v WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM edges WHERE id = 1`).Scan(&n); err != nil || n != 0 {
		t.Errorf("edge 1 after a delete through the view: %d rows, %v", n, err)
	}

	// The confidence promise holds on the new columns.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
		VALUES(1, 3, 2, 'CALLS', 'exact', 'pkg/b.go', 1, 'source_code')`); err == nil {
		t.Error("an exact edge from source_code was accepted")
	}
	if _, err := db.ExecContext(ctx, `UPDATE edge_sources SET name = 'other' WHERE id = 1`); err == nil {
		t.Error("the compiler source id was renamed")
	}
}

// TestEdgeEvidenceFollowsItsFile: deleting a file deletes the edges whose
// evidence is in it, as re-indexing the file did by path before 0031.
func TestEdgeEvidenceFollowsItsFile(t *testing.T) {
	ctx := context.Background()
	db := edgesAt(t, 0)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
		VALUES(1, 2, 3, 'CALLS', 'medium', 'pkg/a.go', 3, 'source_code')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM symbols WHERE file_id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM files WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM edges_v`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d edges evidenced in a deleted file remain (%v)", n, err)
	}
}

// TestEdgeStorageShrinks: the same edges take at least 40% fewer pages,
// table and indexes together, after 0031.
func TestEdgeStorageShrinks(t *testing.T) {
	ctx := context.Background()
	db := edgesAt(t, 30)
	if _, err := db.ExecContext(ctx, `SELECT count(*) FROM dbstat`); err != nil {
		t.Skipf("dbstat is not available: %v", err)
	}
	// 200 files of 50 symbols, each calling ten others from its own file.
	if _, err := db.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 3 UNION ALL SELECT i + 1 FROM n WHERE i < 203)
		INSERT INTO files(id, index_run_id, path, language, content_hash)
		SELECT i, 1, printf('services/billing/internal/handlers/invoice_handler_%03d.go', i), 'go', 'h' FROM n`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 10 UNION ALL SELECT i + 1 FROM n WHERE i < 10009)
		INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source, start_line)
		SELECT i, 1, 3 + i / 50, 'function', 'f' || i, 'p.f' || i, 'high', 'tree-sitter', i % 50 FROM n`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		WITH RECURSIVE k(j) AS (SELECT 1 UNION ALL SELECT j + 1 FROM k WHERE j < 10)
		INSERT INTO edges(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		SELECT 1, s.id, 10 + (s.id + j * 7) % 10000, CASE j % 3 WHEN 0 THEN 'REFERENCES' ELSE 'CALLS' END,
		       CASE j % 2 WHEN 0 THEN 'medium' ELSE 'high' END, f.path, s.start_line + j, 4,
		       'source_code'
		  FROM symbols s JOIN files f ON f.id = s.file_id CROSS JOIN k`); err != nil {
		t.Fatal(err)
	}
	pages := func() int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, `
			SELECT count(*) FROM dbstat
			 WHERE name = 'edges' OR name IN (SELECT name FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'edges')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := pages()
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	after := pages()
	t.Logf("edges and indexes: %d pages before, %d after (%.0f%%)", before, after, 100*float64(after)/float64(before))
	if after*10 > before*6 {
		t.Errorf("edges and indexes: %d pages after, %d before; want at most 60%%", after, before)
	}
}
