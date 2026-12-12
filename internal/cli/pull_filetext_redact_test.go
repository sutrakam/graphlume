package cli

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// A file's searchable text is redacted before it is stored on every local
// index (pipeline newSearchText: security.RedactFile). A pulled index was
// written elsewhere and is not trusted to have done the same, so pull redacts
// the stored text again (file_blobs and files_fts) before it is installed:
// otherwise search, excerpts and outline would serve a credential the local
// indexer never keeps.

const (
	pulledAWSKey   = "AKIAIOSFODNN7EXAMPLE"
	pulledGHToken  = "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"
	pulledEnvValue = "hunter2xyzzyplugh"
	// Same lines as artifactFixtureSrc, so every symbol's span still fits.
	pulledShopText = "package shop\n\n" +
		"func Save() int { return 1 } // key " + pulledAWSKey + "\n\n" +
		"func Create() int { return Save() } // token " + pulledGHToken + "\n"
	pulledEnvText = "db_password: " + pulledEnvValue + "\naws_access_key_id: " + pulledAWSKey + "\n"
)

// secretTextRepo is indexedRepo with a secret-bearing file, whose stored text the
// indexer suppresses in full.
func secretTextRepo(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	writeFiles(t, root, map[string]string{
		"go.mod":              "module example.com/shop\n\ngo 1.22\n",
		"shop.go":             artifactFixtureSrc,
		"config/secrets.yaml": "db_password: placeholder\n",
		"app.yaml":            "name: shop\napi_key: sk_live_abcdef0123456789abcdef\ntoken: " + pulledGHToken + "\n",
	})
	gitRun(t, root, "init", "-q", "-b", "main")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "one")
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

// setStoredText replaces a file's stored text as an indexer that did not
// redact would have written it.
func setStoredText(db *store.DB, path, text string) {
	fileID := setIndexedText(db, path, text)
	z, n, sum := store.EncodeFileBlob(text)
	if _, err := db.ExecContext(context.Background(), `INSERT OR REPLACE INTO file_blobs (file_id, zstd, raw_len, sha256) VALUES (?,?,?,?)`,
		fileID, z, n, sum); err != nil {
		panic(err)
	}
}

// setIndexedText replaces a file's files_fts row alone, leaving file_blobs as
// it was, and returns the file's id.
func setIndexedText(db *store.DB, path, text string) int64 {
	ctx := context.Background()
	var fileID, rowid int64
	if err := db.QueryRowContext(ctx, `
		SELECT m.file_id, m.fts_rowid FROM files_fts_map m JOIN files f ON f.id = m.file_id
		 WHERE f.path = ?`, path).Scan(&fileID, &rowid); err != nil {
		panic(fmt.Sprintf("%s has no stored text: %v", path, err))
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM files_fts WHERE rowid = ?`, rowid); err != nil {
		panic(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO files_fts (rowid, path, content, expanded) VALUES (?,?,?,?)`,
		rowid, path, text, search.ExpandIdentifiers(text)); err != nil {
		panic(err)
	}
	return fileID
}

// setDefinitionText indexes a definition's text as an indexer that did not
// redact the file would have: with the credential on Save's line.
func setDefinitionText(db *store.DB) {
	ctx := context.Background()
	var id int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM symbols WHERE name = 'Save'`).Scan(&id); err != nil {
		panic(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM defs_fts WHERE rowid = ?`, id); err != nil {
		panic(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO defs_fts (rowid, expanded) VALUES (?, ?)`,
		id, search.ExpandIdentifiers("Save func Save() int { return 1 } // key "+pulledAWSKey)); err != nil {
		panic(err)
	}
}

func plantFileTextSecrets(db *store.DB) {
	setStoredText(db, "shop.go", pulledShopText)
	setStoredText(db, "config/secrets.yaml", pulledEnvText)
	setDefinitionText(db)
}

// ftsMatches counts the rows of an FTS5 table a phrase matches.
func ftsMatches(t *testing.T, db *store.DB, table, phrase string) int {
	t.Helper()
	var n int
	must(t, db.QueryRow(`SELECT count(*) FROM `+table+` WHERE `+table+` MATCH ?`, `"`+phrase+`"`).Scan(&n))
	return n
}

func storedText(t *testing.T, db *store.DB, path string) string {
	t.Helper()
	var text sql.NullString
	err := db.QueryRow(`
		SELECT gl_file_blob(fb.zstd, fb.raw_len)
		  FROM files_fts_map m
		  JOIN files f ON f.id = m.file_id
		  JOIN file_blobs fb ON fb.file_id = m.file_id
		 WHERE f.path = ?`, path).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("%s has no stored text", path)
	}
	must(t, err)
	return text.String
}

func assertNoFileTextSecret(t *testing.T, root string) {
	t.Helper()
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	db, err := openReadOnly(context.Background(), dbPath)
	must(t, err)
	defer func() { _ = db.Close() }()

	var shadow int
	must(t, db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'files_fts_content'`).Scan(&shadow))
	if shadow != 0 {
		t.Fatal("the installed index keeps a copy of the text in files_fts")
	}

	shop := storedText(t, db, "shop.go")
	if strings.Contains(shop, pulledAWSKey) || strings.Contains(shop, pulledGHToken) {
		t.Errorf("shop.go's stored text holds a credential:\n%s", shop)
	}
	if !strings.Contains(shop, "[REDACTED:") || !strings.Contains(shop, "func Save() int") {
		t.Errorf("shop.go's stored text was not redacted in place:\n%s", shop)
	}
	env := storedText(t, db, "config/secrets.yaml")
	if strings.Contains(env, pulledEnvValue) || !strings.Contains(env, "suppressed in full") {
		t.Errorf("config/secrets.yaml's stored text was not suppressed:\n%s", env)
	}
	_ = db.Close()
	assertIndexHoldsNoSecret(t, root)
}

// assertIndexHoldsNoSecret checks that no full-text row and no search finds
// a file by a planted credential, and that the code is still found.
func assertIndexHoldsNoSecret(t *testing.T, root string) {
	t.Helper()
	db, err := openReadOnly(context.Background(), filepath.Join(root, IndexDir, IndexFile))
	must(t, err)
	defer func() { _ = db.Close() }()
	for _, phrase := range []string{pulledAWSKey, pulledGHToken, pulledEnvValue} {
		if n := ftsMatches(t, db, "files_fts", phrase); n != 0 {
			t.Errorf("files_fts still matches %q (%d rows)", phrase, n)
		}
	}
	if n := ftsMatches(t, db, "defs_fts", pulledAWSKey); n != 0 {
		t.Errorf("defs_fts still matches %q (%d rows)", pulledAWSKey, n)
	}
	if n := ftsMatches(t, db, "defs_fts", "Save"); n == 0 {
		t.Error("Save's definition text was dropped instead of re-indexed")
	}
	_ = db.Close()

	for _, q := range []string{pulledAWSKey, pulledEnvValue} {
		out, _ := run(t, root, "search", q)
		if strings.Contains(out, "shop.go") || strings.Contains(out, "secrets.yaml") {
			t.Errorf("search %q finds a file by a credential:\n%s", q, out)
		}
	}
	if out, err := run(t, root, "search", "Save"); err != nil || !strings.Contains(out, "shop.go") {
		t.Errorf("search still finds shop.go by its code: %v\n%s", err, out)
	}
	if out, err := run(t, root, "doctor", "--verify-index"); err != nil {
		t.Errorf("doctor --verify-index on the redacted index: %v\n%s", err, out)
	}
}

func TestIndexPullRedactsStoredFileText(t *testing.T) {
	skipUnlessSlow(t)
	gh := installFakeGH(t)
	root := secretTextRepo(t)
	sha := headOf(t, root)
	dir := exportTo(t, root)
	resign(t, dir, plantFileTextSecrets)
	gh.serve(t, sha, 7, zipOfExport(t, dir), false)

	other := cloneOf(t, root)
	if out, err := run(t, other, "index", "pull", "--repo", "acme/shop"); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	assertNoFileTextSecret(t, other)
}

func TestSnapshotPullRedactsStoredFileText(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := secretTextRepo(t)
	snap := snapshotOf(t, root, plantFileTextSecrets)
	clone := cloneOf(t, root)
	if out, err := run(t, clone, "snapshot", "pull", "--from", snap); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	assertNoFileTextSecret(t, clone)
}

// files_fts and defs_fts are contentless, so a candidate can serve clean text
// from file_blobs next to an index built from the unredacted text, where a
// MATCH on a guessed credential tells that the file holds it. Pull indexes
// every file again from the text it serves, so that index is not kept.
func TestSnapshotPullRebuildsIndexFromStoredText(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := secretTextRepo(t)
	snap := snapshotOf(t, root, func(db *store.DB) {
		setIndexedText(db, "shop.go", pulledShopText)
		setIndexedText(db, "config/secrets.yaml", pulledEnvText)
		setDefinitionText(db)
	})
	clone := cloneOf(t, root)
	if out, err := run(t, clone, "snapshot", "pull", "--from", snap); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	assertIndexHoldsNoSecret(t, clone)
}

// file_blobs records each text's SHA-256; a candidate whose text does not
// match it is refused, not installed.
func TestSnapshotPullRefusesTextNotMatchingItsDigest(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := secretTextRepo(t)
	snap := snapshotOf(t, root, func(db *store.DB) {
		if _, err := db.ExecContext(context.Background(), `
			UPDATE file_blobs SET sha256 = zeroblob(32)
			 WHERE file_id = (SELECT id FROM files WHERE path = 'shop.go')`); err != nil {
			panic(err)
		}
	})
	clone := cloneOf(t, root)
	out, err := run(t, clone, "snapshot", "pull", "--from", snap)
	if err == nil {
		t.Fatalf("pull installed a candidate whose stored text does not match its digest:\n%s", out)
	}
	if !strings.Contains(out+err.Error(), "SHA-256") {
		t.Errorf("the refusal does not name the digest: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(clone, IndexDir, IndexFile)); err == nil {
		t.Error("an index was installed")
	}
}

// A candidate the local indexer wrote (its secrets file already suppressed) has
// nothing to redact, so every stored row is installed as it came. Its
// contentless full-text tables are rebuilt from that text
// (TestSnapshotPullRebuildsIndexFromStoredText), so their shadow tables are
// not compared. The one row added is this machine's stamp (index_stamp),
// written as the checked index is installed.
func TestSnapshotPullLeavesRedactedFileTextUntouched(t *testing.T) {
	parallelTest(t)
	skipWithoutGitOrSh(t)
	root := secretTextRepo(t)
	snap := snapshotOf(t, root, func(*store.DB) {})
	dir, _ := unpackSnapshot(t, snap)
	want := rowDigest(t, filepath.Join(dir, indexArtifactDB))
	clone := cloneOf(t, root)
	if out, err := run(t, clone, "snapshot", "pull", "--from", snap); err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	installed := filepath.Join(clone, IndexDir, IndexFile)
	if _, err := os.Stat(installed + "-wal"); err == nil {
		t.Error("pull left a write-ahead log beside the installed index")
	}
	if got := rowDigest(t, installed); got != want {
		t.Error("pull rewrote stored rows of a candidate that had nothing to redact")
	}
	// The fixture exercises each redaction a stored text can carry:
	// a masked configuration value, a credential and a suppressed file.
	db, err := openReadOnly(context.Background(), installed)
	must(t, err)
	defer func() { _ = db.Close() }()
	if app := storedText(t, db, "app.yaml"); !strings.Contains(app, "[REDACTED:") {
		t.Errorf("app.yaml was stored unredacted:\n%s", app)
	}
	if s := storedText(t, db, "config/secrets.yaml"); !strings.Contains(s, "suppressed in full") {
		t.Errorf("config/secrets.yaml was stored unsuppressed:\n%s", s)
	}
}

// rowDigest hashes every row of every table of the database at path, except
// the machine stamp and the full-text tables' shadow tables, in a fixed order.
func rowDigest(t *testing.T, path string) string {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
	must(t, err)
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name <> 'index_stamp' AND sql NOT LIKE 'CREATE VIRTUAL%'
		  AND (name = 'files_fts_map' OR (name NOT LIKE 'files\_fts\_%' ESCAPE '\' AND name NOT LIKE 'defs\_fts\_%' ESCAPE '\'))
		ORDER BY name`)
	must(t, err)
	var tables []string
	for rows.Next() {
		var n string
		must(t, rows.Scan(&n))
		tables = append(tables, n)
	}
	_ = rows.Close()
	h := sha256.New()
	for _, name := range tables {
		r, err := db.QueryContext(ctx, `SELECT * FROM "`+name+`" ORDER BY 1`)
		must(t, err)
		cols, _ := r.Columns()
		for r.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			must(t, r.Scan(ptrs...))
			fmt.Fprintf(h, "%s %v\n", name, vals)
		}
		_ = r.Close()
	}
	return hex.EncodeToString(h.Sum(nil))
}
