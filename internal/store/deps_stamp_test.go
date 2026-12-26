package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// TestADepsDBFromElsewhereIsNotRead: a repository can commit a deps.db, whose
// signatures would be served as read from the pinned version.
func TestADepsDBFromElsewhereIsNotRead(t *testing.T) {
	ctx := context.Background()
	mine, theirs := []byte("0123456789abcdef0123456789abcdef"), []byte("fedcba9876543210fedcba9876543210")
	plant := func(db *DB) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `INSERT INTO dep_packages (ecosystem, import_path, module, version, bytes, last_access)
			VALUES ('go', 'example.com/lib', 'example.com/lib', 'v1.0.0', 10, 1)`); err != nil {
			t.Fatal(err)
		}
	}
	count := func(db *DB) (n int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM dep_packages`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, key := range map[string][]byte{"no stamp": nil, "another machine's stamp": theirs} {
		path := filepath.Join(t.TempDir(), "deps.db")
		if key == nil {
			SetStampKey(nil)
		} else {
			withStampKey(t, key)
		}
		db, err := InitDepsDB(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		plant(db)
		_ = db.Close()

		withStampKey(t, mine)
		if db, err := OpenDepsDBReadOnly(ctx, path); !errors.Is(err, ErrDepsForeign) {
			t.Errorf("%s: opened for reading: %v", name, err)
			if err == nil {
				_ = db.Close()
			}
		}
		if db, err = InitDepsDB(ctx, path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n := count(db); n != 0 {
			t.Errorf("%s: %d planted packages survived", name, n)
		}
		plant(db)
		_ = db.Close()
		// Now it is this machine's own: read, and kept by the next fill.
		if db, err = OpenDepsDBReadOnly(ctx, path); err != nil {
			t.Fatalf("%s: its own deps.db: %v", name, err)
		}
		_ = db.Close()
		if db, err = InitDepsDB(ctx, path); err != nil || count(db) != 1 {
			t.Fatalf("%s: its own deps.db was not kept: %v", name, err)
		}
		_ = db.Close()
	}
}
