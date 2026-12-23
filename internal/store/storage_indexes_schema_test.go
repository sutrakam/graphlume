package store

import (
	"context"
	"strings"
	"testing"
)

func indexNames(t *testing.T, db *DB, table string) map[string]string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(),
		`SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'index' AND tbl_name = ?`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var n, s string
		if err := rows.Scan(&n, &s); err != nil {
			t.Fatal(err)
		}
		out[n] = s
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigration0012Indexes(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 11)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO deferred_schema (name, kind, sql, deferred_unix) VALUES ('idx_refs_run_name', 'index', 'CREATE INDEX idx_refs_run_name ON symbol_references (index_run_id, name)', 0)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 12 {
		t.Fatalf("applied %v, %v; want v12 first", applied, err)
	}

	refs := indexNames(t, db, "symbol_references")
	for _, gone := range []string{"idx_refs_run_name", "idx_refs_file", "idx_refs_status"} {
		if _, ok := refs[gone]; ok {
			t.Errorf("%s survived 0012", gone)
		}
	}
	if s := refs["idx_refs_pending"]; !strings.Contains(s, "WHERE resolution = 'pending'") {
		t.Errorf("idx_refs_pending = %q, want a partial index on pending references", s)
	}

	edges := indexNames(t, db, "edges")
	for _, gone := range []string{"idx_edges_conf", "idx_edges_src_fk", "idx_edges_dst_fk"} {
		if _, ok := edges[gone]; ok {
			t.Errorf("%s survived 0012", gone)
		}
	}
	// 0031 keeps the shape with the kind as an id.
	if !strings.Contains(edges["idx_edges_src"], "(src_id, kind_id, index_run_id)") ||
		!strings.Contains(edges["idx_edges_dst"], "(dst_id, kind_id, index_run_id)") {
		t.Errorf("edge indexes: %v", edges)
	}

	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM deferred_schema WHERE name = 'idx_refs_run_name'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("deferred_schema still holds a dropped index; RestoreDeferred would recreate it")
	}

	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(1, 1, 1, 'function', 'a', 'a', 'high', 'source_code')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(2, 1, 1, 'function', 'b', 'b', 'high', 'source_code')`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed %.60q: %v", s, err)
		}
	}
	_, err = db.ExecContext(ctx, `INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, source, evidence_file, evidence_line)
		VALUES (1, 1, 2, 'CALLS', 'high', '', 'a.go', 1)`)
	if err == nil || !strings.Contains(err.Error(), "edges.source must not be empty") {
		t.Fatalf("an edge with an empty source: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, source, evidence_file, evidence_line)
		VALUES (1, 1, 2, 'CALLS', 'high', 'source_code', 'a.go', 1)`); err != nil {
		t.Fatalf("a valid edge: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE edges_v SET source = '' WHERE src_id = 1`); err == nil {
		t.Fatal("an edge's source was blanked by UPDATE")
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO proof_staging (batch_id, kind, row_id) VALUES (1, 'ruled_out', 10)`); err != nil {
		t.Fatalf("proof_staging: %v", err)
	}
}
