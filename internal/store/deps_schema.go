package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
)

// DepsSchemaVersion is the deps.db schema this build writes.
//
// deps.db is a separate file from index.db with its own version: it holds
// third-party signatures read from the dependency versions a repository pins
// (internal/deps), which outlive any one index run and are evicted on their
// own budget. v1 is the first schema.
const DepsSchemaVersion = 1

// DepsSchemaDDL defines the v1 schema of .graphlume/deps.db.
//
// dep_packages holds one row per imported package of a direct dependency:
// bytes is what its rows cost against the deps.max_mb cap, files_skipped
// how many of its source files were left unread (so an absent symbol is not
// taken for proof of absence), and last_access
// is a tick of deps_clock, a monotonic counter rather than a wall-clock time,
// so least-recently-used order is the same on every run. The ecosystem list
// is closed: a reader for a new one is a schema change.
//
// Like WorkspaceSchemaDDL it carries no PRAGMAs; the DSN sets foreign_keys
// on every connection, which the cascade from a package to its symbols needs.
const DepsSchemaDDL = `
CREATE TABLE IF NOT EXISTS dep_packages (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    ecosystem    TEXT    NOT NULL CHECK (ecosystem IN ('go', 'npm', 'pypi')),
    import_path  TEXT    NOT NULL,
    module       TEXT    NOT NULL,
    version      TEXT    NOT NULL,
    bytes        INTEGER NOT NULL CHECK (bytes >= 0),
    last_access  INTEGER NOT NULL,
    files_skipped INTEGER NOT NULL DEFAULT 0 CHECK (files_skipped >= 0),
    UNIQUE (ecosystem, import_path)
);

CREATE INDEX IF NOT EXISTS idx_dep_packages_lru ON dep_packages(last_access, id);

CREATE TABLE IF NOT EXISTS dep_symbols (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    package_id  INTEGER NOT NULL REFERENCES dep_packages(id) ON DELETE CASCADE,
    name        TEXT    NOT NULL,
    container   TEXT    NOT NULL DEFAULT '',
    kind        TEXT    NOT NULL,
    signature   TEXT    NOT NULL,
    doc         TEXT    NOT NULL DEFAULT '',
    file        TEXT    NOT NULL,
    line        INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_dep_symbols_name ON dep_symbols(package_id, name);

CREATE TABLE IF NOT EXISTS deps_clock (
    id    INTEGER PRIMARY KEY CHECK (id = 1),
    tick  INTEGER NOT NULL
);

INSERT OR IGNORE INTO deps_clock (id, tick) VALUES (1, 0);

CREATE TABLE IF NOT EXISTS schema_version (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    version INTEGER NOT NULL
);
`

// ErrDepsSchemaNewer reports a deps.db written by a newer build, which this
// build neither reads nor writes.
type ErrDepsSchemaNewer struct {
	Found  int
	Latest int
}

func (e *ErrDepsSchemaNewer) Error() string {
	return fmt.Sprintf("deps.db schema is v%d but this build only understands up to v%d; upgrade graphlume",
		e.Found, e.Latest)
}

// ErrDepsSchemaOutdated reports a deps.db older than this build that a
// read-only open cannot upgrade. Found is 0 for a file with no deps schema.
type ErrDepsSchemaOutdated struct {
	Found  int
	Wanted int
}

func (e *ErrDepsSchemaOutdated) Error() string {
	return fmt.Sprintf("deps.db schema is v%d but this build expects v%d; fill it again to upgrade it",
		e.Found, e.Wanted)
}

// depsVersion reads the recorded schema version: 0 when the file has none.
func depsVersion(ctx context.Context, q querier) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_version'`).Scan(&n); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	var v int
	err := q.QueryRowContext(ctx, `SELECT version FROM schema_version WHERE id = 1`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return v, err
}

// depsMigrations upgrades from version N-1 to N, keyed by N, for N > 1. Every
// step must be idempotent: a crash between a step and the version write
// re-runs it. v1 is the baseline DDL, so there is no step yet.
var depsMigrations = map[int]func(ctx context.Context, tx *sql.Tx) error{}

// InitDepsDB opens or creates deps.db, applies its schema and migrates an
// older one. A file written by a newer build is refused with
// *ErrDepsSchemaNewer before anything is changed.
//
// One connection, as hooks.db has: a deps.Store is used by one goroutine at a
// time (a CLI command, or the service's single background fill), every query
// it makes outside a transaction finishes before the next begins, and none is
// made on the store while one of its transactions is open, so nothing waits
// on a second connection. The separate writer, the eight-connection reader
// pool, its pragma sampling and the WAL guard were all cost and no use here.
func InitDepsDB(ctx context.Context, path string) (*DB, error) {
	db, err := Open(ctx, Options{Path: path, SingleConn: true})
	if err != nil {
		return nil, fmt.Errorf("open deps db %s: %w", path, err)
	}
	if err := migrateDeps(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply deps schema %s: %w", path, err)
	}
	return db, nil
}

func migrateDeps(ctx context.Context, db *DB) error {
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	found, err := depsVersion(ctx, tx)
	if err != nil {
		return err
	}
	if found > DepsSchemaVersion {
		return &ErrDepsSchemaNewer{Found: found, Latest: DepsSchemaVersion}
	}
	if _, err := tx.ExecContext(ctx, DepsSchemaDDL); err != nil {
		return err
	}
	for v := max(found, 1) + 1; v <= DepsSchemaVersion; v++ {
		if err := depsMigrations[v](ctx, tx); err != nil {
			return fmt.Errorf("migrate deps schema to v%d: %w", v, err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_version (id, version) VALUES (1, ?)
		 ON CONFLICT(id) DO UPDATE SET version = excluded.version`, DepsSchemaVersion); err != nil {
		return err
	}
	return tx.Commit()
}

// OpenDepsDBReadOnly opens an existing deps.db for lookups. It never creates
// or migrates: a missing file is an error, a newer schema *ErrDepsSchemaNewer
// and an older one (or none) *ErrDepsSchemaOutdated. One connection, as for
// InitDepsDB: a lookup opens it, reads a package and its symbols one query
// after another, and closes it.
func OpenDepsDBReadOnly(ctx context.Context, path string) (*DB, error) {
	// Open creates the parent directory, which a query must not do.
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open deps db %s: %w", path, err)
	}
	db, err := Open(ctx, Options{Path: path, ReadOnly: true, SingleConn: true})
	if err != nil {
		return nil, fmt.Errorf("open deps db %s: %w", path, err)
	}
	v, err := depsVersion(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("read deps schema version %s: %w", path, err)
	}
	switch {
	case v > DepsSchemaVersion:
		_ = db.Close()
		return nil, &ErrDepsSchemaNewer{Found: v, Latest: DepsSchemaVersion}
	case v < DepsSchemaVersion:
		_ = db.Close()
		return nil, &ErrDepsSchemaOutdated{Found: v, Wanted: DepsSchemaVersion}
	}
	return db, nil
}
