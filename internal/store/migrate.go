// Package store owns GraphLume's persistence: schema migration, connection
// setup, and the storage interface the rest of the system codes against.
//
// The storage backend is deliberately behind an interface. SQLite is the
// local-first default, but nothing above this package may assume it.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// migrationOverride, when set, replaces the embedded migrations. Only
// WithMigrationsForTesting sets it.
var migrationOverride atomic.Pointer[fs.FS]

// EmbeddedMigrations returns the migration files this build ships, as
// NNNN_name.sql files at the root of the returned file system.
func EmbeddedMigrations() fs.FS {
	sub, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		// fs.Sub fails only on an invalid path, and "migrations" is a constant.
		panic(err)
	}
	return sub
}

// WithMigrationsForTesting makes this process apply the migrations in fsys
// (NNNN_name.sql at its root) instead of the embedded ones, until restore is
// called. It exists so tests can rehearse an upgrade: an index written by this
// build, then opened by a build that carries one more migration. Production
// code never calls it.
func WithMigrationsForTesting(fsys fs.FS) (restore func()) {
	prev := migrationOverride.Swap(&fsys)
	return func() { migrationOverride.Store(prev) }
}

func migrationSource() fs.FS {
	if p := migrationOverride.Load(); p != nil {
		return *p
	}
	return EmbeddedMigrations()
}

// Migration is a single versioned schema change.
type Migration struct {
	Version  int
	Name     string
	SQL      string
	Checksum string // sha256 of SQL, used to detect edits to shipped migrations
	// DownSQL undoes SQL, from NNNN_name.down.sql beside it. Empty when the
	// migration cannot be undone (it dropped or rewrote data); MigrateDown
	// refuses to cross such a migration. It is not part of Checksum.
	DownSQL string
	// DownLoses names what the down step drops that no re-index rebuilds,
	// from a "-- loses: ..." line in the down step; "" when it loses only
	// what indexing makes again.
	DownLoses string
}

// downLossMarker opens the down-step comment line that names lost data.
const downLossMarker = "-- loses:"

// downLoses reads the "-- loses:" line of a down step.
func downLoses(down string) string {
	for _, line := range strings.Split(down, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), downLossMarker); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// LoadMigrations reads and orders the embedded migrations.
//
// Filenames must be NNNN_name.sql. Version numbers must be unique and are
// applied in ascending order.
func LoadMigrations() ([]Migration, error) {
	src := migrationSource()
	entries, err := fs.ReadDir(src, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations dir: %w", err)
	}

	var out []Migration
	seen := map[int]string{}
	downs := map[string]string{} // NNNN_name -> down SQL
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".down.sql") {
			continue
		}
		body, err := fs.ReadFile(src, e.Name())
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", e.Name(), err)
		}
		downs[strings.TrimSuffix(e.Name(), ".down.sql")] = string(body)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") || strings.HasSuffix(e.Name(), ".down.sql") {
			continue
		}
		base := strings.TrimSuffix(e.Name(), ".sql")
		numStr, name, ok := strings.Cut(base, "_")
		if !ok {
			return nil, fmt.Errorf("migration %q: want NNNN_name.sql", e.Name())
		}
		version, err := strconv.Atoi(numStr)
		if err != nil {
			return nil, fmt.Errorf("migration %q: bad version %q: %w", e.Name(), numStr, err)
		}
		if prev, dup := seen[version]; dup {
			return nil, fmt.Errorf("duplicate migration version %d: %q and %q", version, prev, e.Name())
		}
		seen[version] = e.Name()

		body, err := fs.ReadFile(src, e.Name())
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", e.Name(), err)
		}
		sum := sha256.Sum256(body)
		out = append(out, Migration{
			Version:   version,
			Name:      name,
			SQL:       string(body),
			Checksum:  hex.EncodeToString(sum[:]),
			DownSQL:   downs[base],
			DownLoses: downLoses(downs[base]),
		})
		delete(downs, base)
	}
	for name := range downs {
		return nil, fmt.Errorf("down step %q has no migration %q.sql", name+".down.sql", name)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// shortSum truncates a checksum for display without assuming its length.
// A corrupt or truncated schema_migrations row must produce a clear error,
// never a panic.
func shortSum(s string) string {
	if s == "" {
		return "<empty>"
	}
	if len(s) <= 12 {
		return s
	}
	return s[:12]
}

const migrationTableDDL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version     INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL,
    checksum    TEXT    NOT NULL,
    applied_unix INTEGER NOT NULL
)`

// Migrate brings db up to the latest schema version.
//
// Each migration runs inside its own transaction, so an interrupted run leaves
// the database at the last fully-applied version rather than in a partial
// state. Re-running simply resumes.
//
// Previously-applied migrations are checksum-verified, comments included. A
// shipped migration that has been edited is a correctness hazard — two installs
// would silently have different schemas — so it is a hard error, not a warning.
//
// It runs on the store's writer connection, whose transactions begin
// IMMEDIATE, also when handed the reader pool (db.DB).
func Migrate(ctx context.Context, db *sql.DB, now func() int64) (applied []int, err error) {
	w := writerOf(db)
	// Before anything is written: an index from a newer build must be left
	// exactly as found.
	if err := checkNotNewer(ctx, w); err != nil {
		return nil, err
	}
	// A database with no schema at all is being created here, so it is this
	// machine's: it is stamped once migrated (stamp.go). An existing
	// database, whatever it holds, is not.
	created, err := isEmptyDatabase(ctx, w)
	if err != nil {
		return nil, fmt.Errorf("read the schema: %w", err)
	}
	if created {
		applied, ok, err := migrateCreated(ctx, db, now)
		if err != nil || ok {
			return applied, err
		}
		// Another migrator created it first: upgrade it like any existing one.
	}
	if _, err := w.ExecContext(ctx, migrationTableDDL); err != nil {
		return nil, fmt.Errorf("create schema_migrations: %w", err)
	}

	migrations, err := LoadMigrations()
	if err != nil {
		return nil, err
	}

	type record struct {
		name     string
		checksum string
	}
	existing := map[int]record{}
	rows, err := w.QueryContext(ctx, `SELECT version, name, checksum FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	for rows.Next() {
		var v int
		var r record
		if err := rows.Scan(&v, &r.name, &r.checksum); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		existing[v] = r
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	for _, m := range migrations {
		if prev, done := existing[m.Version]; done {
			if prev.checksum != m.Checksum {
				return applied, fmt.Errorf(
					"migration %04d_%s was modified after being applied (recorded %s, embedded %s); "+
						"shipped migrations are immutable — add a new migration instead",
					m.Version, m.Name, shortSum(prev.checksum), shortSum(m.Checksum))
			}
			continue
		}

		did, err := applyOne(ctx, w, m, now)
		if err != nil {
			return applied, err
		}
		if did {
			applied = append(applied, m.Version)
		}
	}
	return applied, nil
}

// migrateCreated builds the schema of a database Migrate found empty, and
// stamps it, in one transaction. The stamp's table arrives only with
// migration 0022, so stamping after the migrations as separate commits left
// a window: a process killed in it left a partly migrated, unstamped
// database that every later open took for a foreign one (not built here, set
// aside, refused by read-only commands) although this machine had created
// it. In one transaction the database is either still empty, and created
// again by the next open, or complete and stamped.
//
// ok is false when the database was no longer empty once the write lock was
// held: another migrator created it in between, and the caller upgrades it as
// an existing database, unstamped by this call.
//
// Like Migrate it is handed the reader pool and takes the writer itself, so
// the transaction begins IMMEDIATE on the writer whoever calls it.
func migrateCreated(ctx context.Context, db *sql.DB, now func() int64) (applied []int, ok bool, err error) {
	w := writerOf(db)
	migrations, err := LoadMigrations()
	if err != nil {
		return nil, false, err
	}
	// The key is read before the transaction: the writer is a single
	// connection, which the transaction holds until it ends.
	key, err := createdStampKey(ctx, w)
	if err != nil {
		return nil, false, err
	}
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("begin creating the schema: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if empty, err := isEmptyDatabase(ctx, tx); err != nil {
		return nil, false, fmt.Errorf("read the schema: %w", err)
	} else if !empty {
		return nil, false, nil
	}
	if _, err := tx.ExecContext(ctx, migrationTableDDL); err != nil {
		return nil, false, fmt.Errorf("create schema_migrations: %w", err)
	}
	for _, m := range migrations {
		did, err := applyInTx(ctx, tx, m, now)
		if err != nil {
			return nil, false, err
		}
		if did {
			applied = append(applied, m.Version)
		}
	}
	if key != nil {
		if err := writeStamp(ctx, tx, key); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit the new schema: %w", err)
	}
	return applied, true, nil
}

// applyOne applies m in one transaction and reports whether it did. The
// versions Migrate read before were read outside any lock, and another
// process (the hub, a watcher, a second 'graphlume migrate') may have applied
// m since. So the transaction's first statement claims m's row in
// schema_migrations: being a write, it takes the write lock (waiting under
// busy_timeout) before anything is read, and when the row is already there
// another migrator got there first and m is skipped, instead of failing on
// "table already exists". A failure later rolls the claim back with the rest.
func applyOne(ctx context.Context, w *sql.DB, m Migration, now func() int64) (bool, error) {
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin migration %04d: %w", m.Version, err)
	}
	defer func() { _ = tx.Rollback() }()

	did, err := applyInTx(ctx, tx, m, now)
	if err != nil || !did {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit migration %04d_%s: %w", m.Version, m.Name, err)
	}
	return true, nil
}

// applyInTx claims m's row and applies m inside tx, reporting false when the
// row was already there.
func applyInTx(ctx context.Context, tx *sql.Tx, m Migration, now func() int64) (bool, error) {
	res, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations(version, name, checksum, applied_unix) VALUES(?,?,?,?)
		 ON CONFLICT(version) DO NOTHING`,
		m.Version, m.Name, m.Checksum, now(),
	)
	if err != nil {
		return false, fmt.Errorf("record migration %04d_%s: %w", m.Version, m.Name, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, fmt.Errorf("record migration %04d_%s: %w", m.Version, m.Name, err)
	} else if n == 0 {
		var sum string
		if err := tx.QueryRowContext(ctx, `SELECT checksum FROM schema_migrations WHERE version = ?`, m.Version).Scan(&sum); err != nil {
			return false, fmt.Errorf("read migration %04d: %w", m.Version, err)
		}
		if sum != m.Checksum {
			return false, fmt.Errorf(
				"migration %04d_%s was modified after being applied (recorded %s, embedded %s); "+
					"shipped migrations are immutable — add a new migration instead",
				m.Version, m.Name, shortSum(sum), shortSum(m.Checksum))
		}
		return false, nil
	}

	if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
		return false, fmt.Errorf("apply migration %04d_%s: %w", m.Version, m.Name, err)
	}
	if step, ok := dataSteps[m.Name]; ok {
		if err := step(ctx, tx); err != nil {
			return false, fmt.Errorf("apply migration %04d_%s: data step: %w", m.Version, m.Name, err)
		}
	}
	return true, nil
}

// SchemaVersion reports the highest applied migration version, or 0 if the
// database has never been migrated.
func SchemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	var v sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&v)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return 0, nil
		}
		return 0, err
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

// LatestVersion reports the highest migration version embedded in this build.
func LatestVersion() (int, error) {
	migrations, err := LoadMigrations()
	if err != nil {
		return 0, err
	}
	if len(migrations) == 0 {
		return 0, nil
	}
	// LoadMigrations sorts ascending.
	return migrations[len(migrations)-1].Version, nil
}

// ErrSchemaOutdated reports an index written by an older build than this one.
//
// Read-only commands cannot migrate — the database is opened read-only by
// design, so a query never mutates the user's index. Without this check they
// instead fail deep inside a query with a raw driver error ("no such table:
// table_accesses"), which tells the user nothing about the real cause or the
// fix. See ErrSchemaOutdated.Error for the message they get instead.
type ErrSchemaOutdated struct {
	Found  int
	Wanted int
}

func (e *ErrSchemaOutdated) Error() string {
	return fmt.Sprintf(
		"index schema is v%d but this build of graphlume expects v%d — "+
			"run 'graphlume migrate' to upgrade it in place (about a second; 'graphlume index' upgrades it too)",
		e.Found, e.Wanted)
}

// ErrorCode, Fix and Versions are what a server answers with when it cannot
// open the index (internal/uihub reads them through an interface of its own).
func (e *ErrSchemaOutdated) ErrorCode() string             { return "schema_outdated" }
func (e *ErrSchemaOutdated) Fix() string                   { return "graphlume migrate" }
func (e *ErrSchemaOutdated) Versions() (found, wanted int) { return e.Found, e.Wanted }

// ErrSchemaNewer reports an index written by a newer build than this one.
// An older graphlume cannot know what a newer migration changed, so it must
// neither read nor write the index, and no command of this build can upgrade
// it: the fixes are a newer build, or a rebuild.
type ErrSchemaNewer struct {
	Found  int
	Latest int
}

func (e *ErrSchemaNewer) Error() string {
	return fmt.Sprintf(
		"this index was made by a newer graphlume (schema v%d > v%d, the newest this build knows) — "+
			"upgrade graphlume to the version that wrote this index (see 'graphlume version' on the machine that built it)",
		e.Found, e.Latest)
}

// ErrorCode, Fix and Versions: see ErrSchemaOutdated. No command of this
// build repairs a newer index, so Fix is a sentence, not a command. It never
// advises a rebuild: deleting an index a newer build wrote throws away work
// (and human-written tables) that the matching build reads fine.
func (e *ErrSchemaNewer) ErrorCode() string { return "schema_newer" }
func (e *ErrSchemaNewer) Fix() string {
	return "upgrade graphlume to the version that wrote this index (see 'graphlume version' on the machine that built it)"
}
func (e *ErrSchemaNewer) Versions() (found, wanted int) { return e.Found, e.Latest }

// ErrCorrupt reports an index file SQLite cannot read: truncated, overwritten
// or empty.
type ErrCorrupt struct {
	Path  string
	Cause error
}

func (e *ErrCorrupt) Error() string {
	where := "the index"
	if e.Path != "" {
		where = "the index at " + e.Path
	}
	return fmt.Sprintf("%s is corrupt (%v) — repair it with 'graphlume init', which moves the damaged file aside as a backup and creates a new index, then 'graphlume index'",
		where, e.Cause)
}

func (e *ErrCorrupt) Unwrap() error { return e.Cause }

// IsCorrupt reports whether err is SQLite saying the file is not a readable
// database: SQLITE_CORRUPT (11) or SQLITE_NOTADB (26).
func IsCorrupt(err error) bool {
	if err == nil {
		return false
	}
	var ec *ErrCorrupt
	if errors.As(err, &ec) {
		return true
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		if c := coded.Code() & 0xff; c == 11 || c == 26 {
			return true
		}
	}
	msg := err.Error()
	return strings.Contains(msg, "database disk image is malformed") ||
		strings.Contains(msg, "file is not a database")
}

// ExplainCorrupt turns a bare SQLite corruption error from anywhere in a
// command into ErrCorrupt, so the user is told how to recover. Other errors
// pass through.
func ExplainCorrupt(err error) error {
	var ec *ErrCorrupt
	if err == nil || errors.As(err, &ec) || !IsCorrupt(err) {
		return err
	}
	return &ErrCorrupt{Cause: err}
}

func checkNotNewer(ctx context.Context, db *sql.DB) error {
	found, err := SchemaVersion(ctx, db)
	if err != nil {
		return err
	}
	latest, err := LatestVersion()
	if err != nil {
		return err
	}
	if found > latest {
		return &ErrSchemaNewer{Found: found, Latest: latest}
	}
	return nil
}

// CheckVersion verifies db is at the schema version this build expects.
//
// A database ahead of this build is ErrSchemaNewer: an older graphlume cannot
// know what a newer migration changed, and guessing risks silent corruption.
func CheckVersion(ctx context.Context, db *sql.DB) error {
	found, err := SchemaVersion(ctx, db)
	if err != nil {
		return err
	}
	wanted, err := LatestVersion()
	if err != nil {
		return err
	}
	switch {
	case found > wanted:
		return &ErrSchemaNewer{Found: found, Latest: wanted}
	case found < wanted:
		return &ErrSchemaOutdated{Found: found, Wanted: wanted}
	}
	return nil
}

// MigrateDown steps the index schema back to version to, undoing the applied
// migrations above it newest first, and returns the versions it reverted.
//
// Every step on the way must have a down step; if one has not, nothing is
// changed and the error names it. Each step runs in its own transaction with
// the removal of its schema_migrations row, so an interruption leaves the
// index at a version it really is at. An index newer than this build is
// refused (ErrSchemaNewer): this build cannot know what the extra migrations
// made, so it cannot undo them.
func MigrateDown(ctx context.Context, db *sql.DB, to int) (reverted []int, err error) {
	w := writerOf(db)
	if err := checkNotNewer(ctx, w); err != nil {
		return nil, err
	}
	if to < 0 {
		return nil, fmt.Errorf("target schema version %d is below 0", to)
	}
	found, err := SchemaVersion(ctx, w)
	if err != nil {
		return nil, err
	}
	if to >= found {
		return nil, nil
	}
	migrations, err := LoadMigrations()
	if err != nil {
		return nil, err
	}
	var steps []Migration
	for i := len(migrations) - 1; i >= 0; i-- {
		m := migrations[i]
		if m.Version > to && m.Version <= found {
			steps = append(steps, m)
		}
	}
	for _, m := range steps {
		if strings.TrimSpace(m.DownSQL) == "" {
			return nil, fmt.Errorf("cannot step back to v%d: migration %04d_%s has no down step "+
				"(it cannot be undone); restore the copy 'graphlume migrate' kept before upgrading, or rebuild with 'graphlume init' and 'graphlume index'",
				to, m.Version, m.Name)
		}
	}
	for _, m := range steps {
		if err := revertOne(ctx, w, m); err != nil {
			return reverted, err
		}
		reverted = append(reverted, m.Version)
	}
	return reverted, nil
}

// DownLosses lists, for MigrateDown to the same version, what each step back
// drops that no re-index rebuilds, newest first, so a caller can say so
// before anything is dropped.
func DownLosses(ctx context.Context, db *sql.DB, to int) ([]string, error) {
	found, err := SchemaVersion(ctx, writerOf(db))
	if err != nil {
		return nil, err
	}
	migrations, err := LoadMigrations()
	if err != nil {
		return nil, err
	}
	var out []string
	for i := len(migrations) - 1; i >= 0; i-- {
		m := migrations[i]
		if m.Version > to && m.Version <= found && m.DownLoses != "" {
			out = append(out, fmt.Sprintf("%04d_%s: %s", m.Version, m.Name, m.DownLoses))
		}
	}
	return out, nil
}

func revertOne(ctx context.Context, w *sql.DB, m Migration) error {
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reverting %04d: %w", m.Version, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, m.DownSQL); err != nil {
		return fmt.Errorf("revert migration %04d_%s: %w", m.Version, m.Name, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = ?`, m.Version); err != nil {
		return fmt.Errorf("unrecord migration %04d_%s: %w", m.Version, m.Name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reverting %04d_%s: %w", m.Version, m.Name, err)
	}
	return nil
}
