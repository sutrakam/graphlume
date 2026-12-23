package store

import (
	"context"
	"strings"
	"testing"
)

// TestSearchIndexHasNoStemming: a new index tokenizes its full-text tables
// without porter stemming, and files_fts keeps no text (0032_file_blobs).
func TestSearchIndexHasNoStemming(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"files_fts", "defs_fts"} {
		var sqlText string
		if err := db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name = ?`, table).Scan(&sqlText); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if strings.Contains(sqlText, "porter") || !strings.Contains(sqlText, "unicode61") {
			t.Errorf("%s is not tokenized as code: %s", table, sqlText)
		}
	}
	var inline int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content'`).Scan(&inline); err != nil {
		t.Fatal(err)
	}
	if inline != 0 {
		t.Error("files_fts keeps a copy of the text")
	}
}

// TestCodeTokenizerMigrationKeepsText: an index written with the stemmed
// tokenizer, in either text layout, keeps every file's text searchable after
// the upgrade, with its expanded column rewritten as code tokens; the
// definition index is emptied for the next refresh to backfill.
func TestCodeTokenizerMigrationKeepsText(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		name := "inline"
		if compressed {
			name = "compressed"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			db, err := Open(ctx, Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			step := migrationVersion(t, "code_tokenizer")
			onlyMigrations(t, step-1)
			if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
				t.Fatal(err)
			}
			const text = "func getUserID(p parser) {}"
			stmts := []string{
				`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
				`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(7, 1, 'user.go', 'go', 'h')`,
				`INSERT INTO files_fts_map(fts_rowid, file_id) VALUES(3, 7)`,
				`INSERT INTO defs_fts(rowid, expanded) VALUES(5, 'get user id')`,
			}
			if compressed {
				stmts = append(stmts,
					`DROP TABLE files_fts`,
					`CREATE VIRTUAL TABLE files_fts USING fts5(path, content, expanded,
					     tokenize = 'porter unicode61', content = '', contentless_delete = 1)`)
			}
			stmts = append(stmts, `INSERT INTO files_fts(rowid, path, content, expanded) VALUES(3, 'user.go', '`+text+`', 'func get user id parser')`)
			for _, q := range stmts {
				if _, err := db.ExecContext(ctx, q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			if compressed {
				codec, z, err := EncodeFileText(text)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.ExecContext(ctx, `INSERT INTO file_text(file_id, codec, z) VALUES(7, ?, ?)`, codec, z); err != nil {
					t.Fatal(err)
				}
			}

			// Up to this step only: 0032_file_blobs changes the layout again.
			t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations())) // onlyMigrations reads the full list
			onlyMigrations(t, step)
			if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
				t.Fatalf("upgrade: %v", err)
			}

			var sqlText string
			var contentTable int
			if err := db.QueryRowContext(ctx, `
				SELECT (SELECT sql FROM sqlite_master WHERE name = 'files_fts'),
				       (SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content')`).Scan(&sqlText, &contentTable); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(sqlText, "porter") {
				t.Errorf("files_fts still stems: %s", sqlText)
			}
			if (contentTable == 0) != compressed {
				t.Errorf("layout changed: files_fts_content present=%v, compressed=%v", contentTable == 1, compressed)
			}
			for query, want := range map[string]int{"getuserid": 1, "user": 1, "parser": 1, "parsers": 0} {
				var n int
				if err := db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts WHERE files_fts MATCH ? AND rowid = 3`, query).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n != want {
					t.Errorf("MATCH %q found %d rows, want %d", query, n, want)
				}
			}
			var defs int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM defs_fts`).Scan(&defs); err != nil {
				t.Fatal(err)
			}
			if defs != 0 {
				t.Errorf("defs_fts kept %d stemmed rows; want them left for the backfill", defs)
			}
		})
	}
}
