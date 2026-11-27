package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInitDepsDBRecordsVersionAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deps.db")
	for i := 0; i < 2; i++ {
		db, err := InitDepsDB(ctx, path)
		if err != nil {
			t.Fatalf("init #%d: %v", i, err)
		}
		v, err := depsVersion(ctx, db)
		if err != nil || v != DepsSchemaVersion {
			t.Fatalf("version = %d, %v; want %d", v, err, DepsSchemaVersion)
		}
		_ = db.Close()
	}
}

// TestDepsSchemaUpDown: up, an empty file becomes a v1 deps.db with both
// tables and the access clock; down, a deps.db written by a newer build is
// refused by this one, by the writer and the reader alike, and left exactly
// as found.
func TestDepsSchemaUpDown(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deps.db")

	db, err := InitDepsDB(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"dep_packages", "dep_symbols", "deps_clock", "schema_version"} {
		if !tableExists(t, db, table) {
			t.Fatalf("v%d deps.db has no %s table", DepsSchemaVersion, table)
		}
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO dep_packages (ecosystem, import_path, module, version, bytes, last_access)
		 VALUES ('go', 'example.com/lib', 'example.com/lib', 'v1.0.0', 10, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO dep_symbols (package_id, name, kind, signature, file, line)
		 VALUES (1, 'Hello', 'function', 'func Hello() string', 'lib.go', 3)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE schema_version SET version = ?`, DepsSchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	var newer *ErrDepsSchemaNewer
	if _, err := InitDepsDB(ctx, path); !errors.As(err, &newer) || newer.Found != DepsSchemaVersion+1 {
		t.Fatalf("this build migrating a newer deps.db = %v, want ErrDepsSchemaNewer", err)
	}
	if _, err := OpenDepsDBReadOnly(ctx, path); !errors.As(err, &newer) {
		t.Fatalf("this build reading a newer deps.db = %v, want ErrDepsSchemaNewer", err)
	}

	raw, err := Open(ctx, Options{Path: path, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if v, _ := depsVersion(ctx, raw); v != DepsSchemaVersion+1 {
		t.Fatalf("the refusal changed the schema version to %d", v)
	}
	if n := countRows(t, raw, "dep_symbols"); n != 1 {
		t.Fatalf("the refusal touched the symbols: %d rows, want 1", n)
	}
}

func TestDepsSymbolsCascadeWithTheirPackage(t *testing.T) {
	ctx := context.Background()
	db, err := InitDepsDB(ctx, filepath.Join(t.TempDir(), "deps.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO dep_packages (ecosystem, import_path, module, version, bytes, last_access)
		 VALUES ('go', 'example.com/lib', 'example.com/lib', 'v1.0.0', 10, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO dep_symbols (package_id, name, kind, signature, file, line)
		 VALUES (1, 'Hello', 'function', 'func Hello() string', 'lib.go', 3)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM dep_packages`); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, "dep_symbols"); n != 0 {
		t.Fatalf("evicting a package left %d of its symbols behind", n)
	}
}

func TestDepsPackagesRejectUnknownEcosystem(t *testing.T) {
	ctx := context.Background()
	db, err := InitDepsDB(ctx, filepath.Join(t.TempDir(), "deps.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO dep_packages (ecosystem, import_path, module, version, bytes, last_access)
		 VALUES ('maven', 'com.x:y', 'com.x:y', '1', 10, 1)`); err == nil {
		t.Fatal("deps.db accepted an ecosystem it has no reader for")
	}
}

func TestOpenDepsDBReadOnlyDoesNotCreateAndRejectsWrites(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope", "deps.db")
	if _, err := OpenDepsDBReadOnly(ctx, missing); err == nil {
		t.Fatal("missing file must be an error")
	}
	if _, err := os.Stat(filepath.Dir(missing)); err == nil {
		t.Fatal("a query-path open created the parent directory")
	}

	path := filepath.Join(dir, "deps.db")
	w, err := InitDepsDB(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	ro, err := OpenDepsDBReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.ExecContext(ctx, `DELETE FROM dep_packages`); err == nil {
		t.Fatal("write through a read-only handle succeeded")
	}
}

func TestOpenDepsDBReadOnlyRefusesAnUnversionedFile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deps.db")
	raw, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `CREATE TABLE unrelated (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	var outdated *ErrDepsSchemaOutdated
	if _, err := OpenDepsDBReadOnly(ctx, path); !errors.As(err, &outdated) || outdated.Found != 0 {
		t.Fatalf("read-only open of a file with no deps schema = %v, want ErrDepsSchemaOutdated", err)
	}
}
