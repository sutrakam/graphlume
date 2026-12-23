package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// TestInterruptedCreationLeavesNoUnstampedSchema: a database Migrate creates
// gets its whole schema and its stamp in one transaction. A creation that
// stops part way (here a failing last migration; in the field a kill) leaves
// the database empty, so the next Migrate creates and stamps it, instead of
// leaving a partly built, unstamped schema every later open takes for one
// another machine made.
func TestInterruptedCreationLeavesNoUnstampedSchema(t *testing.T) {
	ctx := context.Background()
	key := []byte("0123456789abcdef0123456789abcdef")
	withStampKey(t, key)

	fsys := fstest.MapFS{}
	shipped := EmbeddedMigrations()
	entries, err := fs.ReadDir(shipped, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		body, err := fs.ReadFile(shipped, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		fsys[e.Name()] = &fstest.MapFile{Data: body}
	}
	fsys["9999_boom.sql"] = &fstest.MapFile{Data: []byte("THIS IS NOT SQL;")}
	restore := WithMigrationsForTesting(fsys)

	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		restore()
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	_, err = Migrate(ctx, db.DB, func() int64 { return 1 })
	restore()
	if err == nil {
		t.Fatal("Migrate with a failing migration succeeded")
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("an interrupted creation left %d schema objects; want an empty database", n)
	}

	if _, err := Migrate(ctx, db.DB, func() int64 { return 2 }); err != nil {
		t.Fatal(err)
	}
	if st, err := ReadStamp(ctx, db.DB, key); err != nil || st != StampValid {
		t.Fatalf("the database created on the second try: stamp %v, %v; want valid", st, err)
	}
}

func withStampKey(t *testing.T, key []byte) {
	t.Helper()
	SetStampKey(func() ([]byte, error) { return key, nil })
	t.Cleanup(func() { SetStampKey(nil) })
}

// TestMigrateStampsOnlyTheDatabaseItCreates: a database Migrate creates is
// this machine's and is stamped; an existing one, which Migrate only
// upgrades, is not, whatever it holds.
func TestMigrateStampsOnlyTheDatabaseItCreates(t *testing.T) {
	ctx := context.Background()
	key := []byte("0123456789abcdef0123456789abcdef")
	dir := t.TempDir()

	// Built before any key was set (another machine, an older build): no
	// stamp, and migrating it later does not add one.
	old := filepath.Join(dir, "old.db")
	db, err := Open(ctx, Options{Path: old})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, db.DB, func() int64 { return 1 }); err != nil {
		t.Fatal(err)
	}
	withStampKey(t, key)
	if _, err := Migrate(ctx, db.DB, func() int64 { return 2 }); err != nil {
		t.Fatal(err)
	}
	if st, err := ReadStamp(ctx, db.DB, key); err != nil || st != StampMissing {
		t.Fatalf("an existing database after Migrate: stamp %v, %v; want missing", st, err)
	}
	_ = db.Close()

	fresh := filepath.Join(dir, "new.db")
	db, err = Open(ctx, Options{Path: fresh})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := Migrate(ctx, db.DB, func() int64 { return 1 }); err != nil {
		t.Fatal(err)
	}
	if st, err := ReadStamp(ctx, db.DB, key); err != nil || st != StampValid {
		t.Fatalf("a created database: stamp %v, %v; want valid", st, err)
	}
	if st, _ := ReadStamp(ctx, db.DB, []byte("another machine's key, 32 bytes!")); st != StampInvalid {
		t.Fatalf("under another key the stamp reads %v; want invalid", st)
	}
	if err := ClearStamp(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	if st, _ := ReadStamp(ctx, db.DB, key); st != StampMissing {
		t.Fatalf("after ClearStamp: %v", st)
	}
	if err := WriteStamp(ctx, db.DB, key); err != nil {
		t.Fatal(err)
	}
	if st, _ := ReadStamp(ctx, db.DB, key); st != StampValid {
		t.Fatalf("after WriteStamp: %v", st)
	}
	// A forged row: the MAC of a different nonce.
	if _, err := db.Writer().ExecContext(ctx, `UPDATE index_stamp SET nonce = 'forged'`); err != nil {
		t.Fatal(err)
	}
	if st, _ := ReadStamp(ctx, db.DB, key); st != StampInvalid {
		t.Fatalf("a row whose nonce was changed reads %v", st)
	}

	mem, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mem.Close() }()
	if st, _ := ReadStamp(ctx, mem.DB, key); st != StampMissing {
		t.Fatalf("an in-memory database was stamped: %v", st)
	}
}
