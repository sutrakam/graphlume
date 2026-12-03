package store

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The upgrade to modernc.org/sqlite v1.63.0 brings SQLite 3.54.1. The index
// relies on planner behaviour (INDEXED BY hints, partial indexes) that a
// silent downgrade would change, so the version is pinned by a test.
func TestSQLiteIs3541OrNewer(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var v string
	if err := db.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(v, ".")
	if len(parts) < 3 {
		t.Fatalf("sqlite_version() = %q, want x.y.z", v)
	}
	n := 0
	for _, p := range parts[:3] {
		x, err := strconv.Atoi(p)
		if err != nil {
			t.Fatalf("sqlite_version() = %q: %v", v, err)
		}
		n = n*1000 + x
	}
	if n < 3_054_001 {
		t.Fatalf("SQLite %s, want 3.54.1 or newer (modernc.org/sqlite >= v1.61.0)", v)
	}
}

// v1.63.0: a zero-length BLOB scans as []byte{}, not nil. Written back, the
// nil of older releases failed a BLOB NOT NULL constraint. Pinned so a
// downgrade, or code that starts comparing a scanned BLOB with nil, is caught.
func TestEmptyBlobScansAsEmptyNotNil(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "blob.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `CREATE TABLE b (v BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO b (v) VALUES (x'')`); err != nil {
		t.Fatal(err)
	}
	var got []byte
	if err := db.QueryRowContext(ctx, `SELECT v FROM b`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty BLOB scanned as %#v, want []byte{}", got)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO b (v) VALUES (?)`, got); err != nil {
		t.Fatalf("writing the scanned empty BLOB back: %v", err)
	}
}

// The build flags the index depends on survive the upgrade.
func TestCompileOptionsKeepWhatTheIndexNeeds(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `PRAGMA compile_options`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			t.Fatal(err)
		}
		have[o] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ENABLE_FTS5", "ENABLE_DBSTAT_VTAB"} {
		if !have[want] {
			t.Errorf("compile option %s missing after the upgrade", want)
		}
	}
}
