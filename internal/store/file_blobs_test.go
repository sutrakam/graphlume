package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestFileBlobRoundTrip(t *testing.T) {
	for _, s := range []string{"", "x", strings.Repeat("package p\nfunc F() {}\n", 500), "héllo wörld \x00 end"} {
		z, n, sum := EncodeFileBlob(s)
		if n != len(s) {
			t.Fatalf("raw_len %d, want %d", n, len(s))
		}
		if want := sha256.Sum256([]byte(s)); !bytes.Equal(sum, want[:]) {
			t.Fatalf("sha256 of %d bytes is wrong", len(s))
		}
		got, err := DecodeFileBlob(z, int64(n))
		if err != nil || got != s {
			t.Fatalf("round trip of %d bytes: %v", len(s), err)
		}
	}
	z, n, _ := EncodeFileBlob("package a\n")
	if _, err := DecodeFileBlob(z, int64(n+1)); err == nil {
		t.Fatal("a blob whose length disagrees with raw_len must not decode")
	}
}

// TestFTSHasNoContentCopy: files_fts keeps no copy of the text in a new index
// or in one upgraded from either earlier layout; each file's text is in
// file_blobs, compressed, once, and stays searchable.
func TestFTSHasNoContentCopy(t *testing.T) {
	ctx := context.Background()
	t.Run("new", func(t *testing.T) {
		db, err := Open(ctx, Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
			t.Fatal(err)
		}
		assertNoContentCopy(t, db)
	})
	for _, compressed := range []bool{false, true} {
		name := "upgrade-inline"
		if compressed {
			name = "upgrade-compressed"
		}
		t.Run(name, func(t *testing.T) {
			db, err := Open(ctx, Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			step := migrationVersion(t, "file_blobs")
			onlyMigrations(t, step-1)
			if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
				t.Fatal(err)
			}
			const text = "package user\n\nfunc getUserID(p parser) {}\n"
			stmts := []string{
				`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`,
				`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(7, 1, 'user.go', 'go', 'h')`,
				`INSERT INTO files_fts_map(fts_rowid, file_id) VALUES(3, 7)`,
			}
			if compressed {
				stmts = append(stmts,
					`DROP TABLE files_fts`,
					`CREATE VIRTUAL TABLE files_fts USING fts5(path, content, expanded,
					     tokenize = 'unicode61', content = '', contentless_delete = 1)`)
			}
			stmts = append(stmts, `INSERT INTO files_fts(rowid, path, content, expanded) VALUES(3, 'user.go', '`+text+`', 'package user func get user id getuserid parser')`)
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
			t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
			if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
				t.Fatalf("upgrade: %v", err)
			}
			assertNoContentCopy(t, db)

			var got string
			var rawLen int64
			var sum []byte
			if err := db.QueryRowContext(ctx,
				`SELECT gl_file_blob(zstd, raw_len), raw_len, sha256 FROM file_blobs WHERE file_id = 7`).Scan(&got, &rawLen, &sum); err != nil {
				t.Fatal(err)
			}
			want := sha256.Sum256([]byte(text))
			if got != text || rawLen != int64(len(text)) || !bytes.Equal(sum, want[:]) {
				t.Fatalf("file_blobs row: text %q raw_len %d; want the file's text", got, rawLen)
			}
			for query, wantN := range map[string]int{"getuserid": 1, "user": 1, `"func getUserID"`: 1, "parsers": 0} {
				var n int
				if err := db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts WHERE files_fts MATCH ? AND rowid = 3`, query).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n != wantN {
					t.Errorf("MATCH %s found %d rows, want %d", query, n, wantN)
				}
			}
			if _, err := db.ExecContext(ctx, `DELETE FROM files WHERE id = 7`); err != nil {
				t.Fatal(err)
			}
			if n := countRows(t, db, "file_blobs"); n != 0 {
				t.Fatalf("file_blobs kept %d rows after their file went", n)
			}
		})
	}
}

func assertNoContentCopy(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	var shadow int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content'`).Scan(&shadow); err != nil {
		t.Fatal(err)
	}
	if shadow != 0 && countRows(t, db, "files_fts_content") != 0 {
		t.Fatal("files_fts_content holds a copy of the text")
	}
	if !tableExists(t, db, "file_blobs") {
		t.Fatal("file_blobs is missing")
	}
	if tableExists(t, db, "file_text") {
		t.Fatal("file_text is still there; its rows belong in file_blobs")
	}
}

// TestFileBlobDecodeIsBounded: raw_len and the frame come from an index that
// may have been pulled from elsewhere, so neither may make a read allocate
// past the largest indexable file. A huge raw_len and a small frame that
// expands past the cap are errors, not a panic or an exhausted heap.
func TestFileBlobDecodeIsBounded(t *testing.T) {
	if MaxFileBlobBytes != config.HardMaxFileBytes {
		t.Fatalf("MaxFileBlobBytes %d, want config.HardMaxFileBytes %d", MaxFileBlobBytes, config.HardMaxFileBytes)
	}
	z, _, _ := EncodeFileBlob("package a\n")
	for _, n := range []int64{1 << 40, MaxFileBlobBytes + 1} {
		if _, err := DecodeFileBlob(z, n); err == nil {
			t.Fatalf("raw_len %d decoded", n)
		}
	}
	// A bomb: 64 MiB of zeros compresses to a few KiB.
	bomb, _, _ := EncodeFileBlob(strings.Repeat("\x00", 64<<20))
	if len(bomb) > 1<<20 {
		t.Fatalf("bomb frame is %d bytes", len(bomb))
	}
	for _, n := range []int64{64 << 20, MaxFileBlobBytes, 10} {
		if _, err := DecodeFileBlob(bomb, n); err == nil {
			t.Fatalf("a frame expanding past the cap decoded with raw_len %d", n)
		}
	}
	// The SQL function refuses the same rows.
	db, err := Open(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var s sql.NullString
	if err := db.QueryRowContext(context.Background(),
		`SELECT `+FileBlobFunc+`(?, ?)`, z, int64(1)<<40).Scan(&s); err == nil {
		t.Fatal("gl_file_blob decoded a raw_len of 1<<40")
	}
	// Text at the cap still round-trips.
	big := strings.Repeat("a", int(MaxFileBlobBytes))
	bz, bn, _ := EncodeFileBlob(big)
	if got, err := DecodeFileBlob(bz, int64(bn)); err != nil || len(got) != len(big) {
		t.Fatalf("text at the cap: %d bytes, %v", len(got), err)
	}
}
