package store

import (
	"context"
	"database/sql"
	"testing"
)

// TestSymbolHashesMigration: migrating an index that already holds symbols
// adds sig_hash and body_hash as NULL ("not computed"), so a definition
// written before them is never read as unchanged.
func TestSymbolHashesMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 29)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(1,1,1,'function','F','a.go:F','high','tree-sitter')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 30 {
		t.Fatalf("applied %v, %v; want v30 first", applied, err)
	}
	var sig, body sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT sig_hash, body_hash FROM symbols WHERE id = 1`).Scan(&sig, &body); err != nil {
		t.Fatal(err)
	}
	if sig.Valid || body.Valid {
		t.Errorf("an existing symbol has sig_hash %v, body_hash %v after the migration; want both NULL", sig, body)
	}
}
