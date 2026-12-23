package store

import (
	"context"
	"strings"
	"testing"
)

// TestMigration0018FileText: migrating an index that has indexed text adds an
// empty file_text and leaves files_fts as it was, so the default layout does
// not change; file_text rows go with their file; the SQL reader function
// returns the stored text and falls back to the FTS column.
func TestMigration0018FileText(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 17)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO files_fts(rowid, path, content, expanded) VALUES(1, 'a.go', 'package a', 'package a')`,
		`INSERT INTO files_fts_map(fts_rowid, file_id) VALUES(1, 1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// Up to 0018 only: 0032_file_blobs moves the text out of file_text.
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations())) // onlyMigrations reads the full list
	onlyMigrations(t, 18)
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 18 {
		t.Fatalf("applied %v, %v; want v18 first", applied, err)
	}
	var rows, content int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM file_text), (SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content')`).Scan(&rows, &content); err != nil {
		t.Fatal(err)
	}
	if rows != 0 || content != 1 {
		t.Errorf("file_text rows %d (want 0), files_fts_content tables %d (want 1)", rows, content)
	}
	var mine int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts WHERE files_fts MATCH 'package'`).Scan(&mine); err != nil || mine != 1 {
		t.Fatalf("search after migrating: %d, %v", mine, err)
	}

	text := strings.Repeat("package a\n", 100)
	codec, z, err := EncodeFileText(text)
	if err != nil || codec != FileTextFlate {
		t.Fatalf("EncodeFileText: codec %d, %v", codec, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO file_text(file_id, codec, z) VALUES(1, ?, ?)`, codec, z); err != nil {
		t.Fatal(err)
	}
	read := `SELECT gl_file_text(x.content, ft.codec, ft.z) FROM files_fts x JOIN files_fts_map m ON m.fts_rowid = x.rowid LEFT JOIN file_text ft ON ft.file_id = m.file_id`
	var got string
	if err := db.QueryRowContext(ctx, read).Scan(&got); err != nil || got != text {
		t.Fatalf("reader with a file_text row: %d bytes, %v", len(got), err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM files WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM file_text`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("file_text after its file went: %d, %v", rows, err)
	}
}
