package store

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// onlyMigrations makes this process apply only the embedded migrations
// numbered up to and including max: the build that shipped before the next
// one.
func onlyMigrations(t *testing.T, max int) {
	t.Helper()
	fsys := fstest.MapFS{}
	embedded := EmbeddedMigrations()
	entries, err := fs.ReadDir(embedded, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		num, _, _ := strings.Cut(e.Name(), "_")
		if v, err := strconv.Atoi(num); err != nil || v > max {
			continue
		}
		body, err := fs.ReadFile(embedded, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		fsys[e.Name()] = &fstest.MapFile{Data: body}
	}
	t.Cleanup(WithMigrationsForTesting(fsys))
}

func tableExists(t *testing.T, db *DB, name string) bool {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func insertEmbedding(t *testing.T, db *DB, symbolID int64, fill byte) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(),
		`INSERT INTO symbol_embeddings(symbol_id, text_hash, scale, vec_int8, vec_bin) VALUES(?,?,?,?,?)`,
		symbolID, bytes.Repeat([]byte{fill}, 32), 0.125, bytes.Repeat([]byte{fill}, 16), []byte{fill, fill}); err != nil {
		t.Fatalf("insert embedding for symbol %d: %v", symbolID, err)
	}
}

func countRows(t *testing.T, db *DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestMigration0002UpDown: up, an index written by the v1 build gains the
// semantic tables and keeps its run; down, the v1 build refuses the upgraded
// index (it cannot know what v2 added) and leaves it exactly as found.
func TestMigration0002UpDown(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	onlyMigrations(t, 1)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != 1 {
		t.Fatalf("v1 build wrote schema v%d", v)
	}
	if tableExists(t, db, "symbol_embeddings") || tableExists(t, db, "semantic_meta") {
		t.Fatal("the v1 schema already has the semantic tables")
	}
	seedRunFileSymbols(t, db.DB)

	// Up: the current build.
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest < 2 {
		t.Fatalf("this build ships schema v%d; the semantic migration is v2", latest)
	}
	var outdated *ErrSchemaOutdated
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &outdated) {
		t.Fatalf("CheckVersion on the v1 index = %v, want ErrSchemaOutdated", err)
	}
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil {
		t.Fatalf("upgrade to v2: %v", err)
	}
	if len(applied) == 0 || applied[0] != 2 {
		t.Fatalf("applied %v, want v2 first", applied)
	}
	if !tableExists(t, db, "symbol_embeddings") || !tableExists(t, db, "semantic_meta") {
		t.Fatal("the upgrade did not create the semantic tables")
	}
	if n := countRows(t, db, "symbols"); n != 2 {
		t.Fatalf("the upgrade disturbed the existing symbols: %d rows, want 2", n)
	}
	// A vector can hang off a symbol written before the table existed.
	insertEmbedding(t, db, 1, 7)
	if _, err := db.ExecContext(ctx, `INSERT INTO semantic_meta(k, v) VALUES('model_id', 'tiny-test-int8')`); err != nil {
		t.Fatal(err)
	}
	if again, err := Migrate(ctx, db.DB, fixedClock()); err != nil || len(again) != 0 {
		t.Fatalf("re-running Migrate applied %v (%v); want nothing", again, err)
	}

	// Down: the v1 build opens the v2 index.
	onlyMigrations(t, 1)
	var newer *ErrSchemaNewer
	if _, err := Migrate(ctx, db.DB, fixedClock()); !errors.As(err, &newer) {
		t.Fatalf("the v1 build migrating a v2 index = %v, want ErrSchemaNewer", err)
	}
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("the v1 build reading a v2 index = %v, want ErrSchemaNewer", err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != latest {
		t.Fatalf("the refusal changed the schema version to %d", v)
	}
	if n := countRows(t, db, "symbol_embeddings"); n != 1 {
		t.Fatalf("the refusal touched the vectors: %d rows, want 1", n)
	}
}

// TestSymbolDeleteCascadesEmbedding: symbols are replaced by deleting their
// file (an incremental update) or their run (publishing a rebuild), never by
// UPDATE, so a vector must go with its symbol on every one of those paths.
func TestSymbolDeleteCascadesEmbedding(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedRunFileSymbols(t, db.DB)
	insertEmbedding(t, db, 1, 1)
	insertEmbedding(t, db, 2, 2)

	if _, err := db.ExecContext(ctx, `DELETE FROM symbols WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "symbol_embeddings"); n != 1 {
		t.Fatalf("deleting a symbol left %d vectors, want 1", n)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM files WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "symbol_embeddings"); n != 0 {
		t.Fatalf("deleting the file left %d vectors, want 0", n)
	}

	seedRunFileSymbols2(t, db)
	insertEmbedding(t, db, 3, 3)
	if _, err := db.ExecContext(ctx, `DELETE FROM index_runs WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "symbol_embeddings"); n != 0 {
		t.Fatalf("deleting the run left %d vectors, want 0", n)
	}

	// A vector for a symbol that does not exist is refused, not orphaned.
	if _, err := db.ExecContext(ctx,
		`INSERT INTO symbol_embeddings(symbol_id, text_hash, scale, vec_int8, vec_bin) VALUES(99, zeroblob(32), 0, x'00', x'00')`); err == nil {
		t.Fatal("a vector for a missing symbol was accepted")
	}
	// A text hash that is not a SHA-256 is refused.
	if _, err := db.ExecContext(ctx,
		`INSERT INTO symbol_embeddings(symbol_id, text_hash, scale, vec_int8, vec_bin) VALUES(3, x'00', 0, x'00', x'00')`); err == nil {
		t.Fatal("a 1-byte text hash was accepted")
	}
}

func seedRunFileSymbols2(t *testing.T, db *DB) {
	t.Helper()
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(2, 'indexing', 0)`,
		`INSERT INTO files(id, index_run_id, path, content_hash) VALUES(2, 2, 'b.go', 'h2')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
		 VALUES(3, 2, 2, 'function', 'C', 'pkg.C', 'high', 'source_code')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("seed %.40q: %v", s, err)
		}
	}
}

// TestSnapshotCarriesVectors: a snapshot and an index artifact are both
// VACUUM INTO copies, so the vectors and the meta that names their model
// travel with them byte for byte.
func TestSnapshotCarriesVectors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src, err := Open(ctx, Options{Path: filepath.Join(dir, "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if _, err := Migrate(ctx, src.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	seedRunFileSymbols(t, src.DB)
	insertEmbedding(t, src, 2, 9)
	if _, err := src.ExecContext(ctx, `INSERT INTO semantic_meta(k, v) VALUES('model_sha256', 'abc')`); err != nil {
		t.Fatal(err)
	}

	snap := filepath.Join(dir, "snap.db")
	if _, err := src.ExecContext(ctx, `VACUUM INTO ?`, snap); err != nil {
		t.Fatal(err)
	}
	dst, err := Open(ctx, Options{Path: snap})
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := CheckVersion(ctx, dst.DB); err != nil {
		t.Fatalf("snapshot schema: %v", err)
	}
	var id int64
	var hash, q, bin []byte
	var scale float64
	if err := dst.QueryRowContext(ctx,
		`SELECT symbol_id, text_hash, scale, vec_int8, vec_bin FROM symbol_embeddings`).
		Scan(&id, &hash, &scale, &q, &bin); err != nil {
		t.Fatalf("read the snapshot's vector: %v", err)
	}
	if id != 2 || !bytes.Equal(hash, bytes.Repeat([]byte{9}, 32)) || scale != 0.125 ||
		!bytes.Equal(q, bytes.Repeat([]byte{9}, 16)) || !bytes.Equal(bin, []byte{9, 9}) {
		t.Fatalf("snapshot vector differs: id=%d scale=%v", id, scale)
	}
	var sha string
	if err := dst.QueryRowContext(ctx, `SELECT v FROM semantic_meta WHERE k = 'model_sha256'`).Scan(&sha); err != nil || sha != "abc" {
		t.Fatalf("snapshot meta = %q (%v)", sha, err)
	}
}
