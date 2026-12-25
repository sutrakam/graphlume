package store

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// HooksSchemaVersion is the hooks.db schema this build writes.
//
// hooks.db is a file of its own, as deps.db is. It is not a table of index.db
// because an index is rebuilt, replaced by `init --force`, and packed and
// shared (snapshot, index artifacts), and a machine's command ledger must not
// be lost with the first two or travel with the last; and because the hook
// writes while an index run holds index.db's write lock for seconds.
// v2 adds hook_focus and hook_reads (the PostToolUse recorder). v3 adds
// hook_searches (the enrich mode's reminder schedule). v4 adds
// telemetry_events (what the MCP answers that spare a read were worth); v5
// added hook_shown and v6 hook_repeats; v7 the columns in hooksColumns.
const HooksSchemaVersion = 7

// hooksColumns are the columns added to a table after its first version, for a
// file that has the table without them. A new file has them from the DDL.
var hooksColumns = []struct{ table, column, decl string }{
	{"hook_reads", "file_hash", "TEXT NOT NULL DEFAULT ''"},
	{"hook_repeats", "wrapped", "INTEGER NOT NULL DEFAULT 0 CHECK (wrapped IN (0, 1))"},
}

// HooksSchemaDDL defines the schema of .graphlume/hooks.db.
//
// There is nowhere to put a command, a prompt or file contents: a command is
// its SHA-256, and the rest are labels, counters, an exit code and the path of
// a local log. exit_code is NULL on a routing decision and set on a wrapped
// command that ran, which is how the two are told apart.
const HooksSchemaDDL = `
CREATE TABLE IF NOT EXISTS hook_rewrites (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id       TEXT    NOT NULL DEFAULT '',
    ts               INTEGER NOT NULL,
    tool_name        TEXT    NOT NULL,
    orig_cmd_hash    TEXT    NOT NULL CHECK (length(orig_cmd_hash) = 64),
    route_target     TEXT    NOT NULL CHECK (route_target IN
                     ('wrap_compress','semantic_diff','read_guard','grep_guard','passthrough')),
    raw_bytes        INTEGER NOT NULL DEFAULT 0 CHECK (raw_bytes >= 0),
    compressed_bytes INTEGER NOT NULL DEFAULT 0 CHECK (compressed_bytes >= 0),
    exit_code        INTEGER,
    tee_path         TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_hook_rewrites_cmd ON hook_rewrites(session_id, orig_cmd_hash);
CREATE INDEX IF NOT EXISTS idx_hook_rewrites_ts ON hook_rewrites(ts);

CREATE TABLE IF NOT EXISTS schema_version (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    version INTEGER NOT NULL
);

-- v2. What a GraphLume MCP answer named, per session: a file (the SHA-256 of
-- its repository-relative path, hookledger.PathKey) and a line. Never a name
-- or a line of code.
CREATE TABLE IF NOT EXISTS hook_focus (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT    NOT NULL DEFAULT '',
    ts         INTEGER NOT NULL,
    path_hash  TEXT    NOT NULL CHECK (length(path_hash) = 64),
    line       INTEGER NOT NULL CHECK (line > 0)
);
CREATE INDEX IF NOT EXISTS idx_hook_focus ON hook_focus(session_id, path_hash, ts);

-- v2. Each Read the session made (bytes it returned, as the PostToolUse
-- recorder saw them) and each Read the hook narrowed (rewritten = 1).
-- path_hash is hookledger.FileKey of file_path, the same value
-- hook_rewrites.orig_cmd_hash holds for a Read. A row with rewritten = 1 and
-- ranged = 0 is a Write of the file that the interlock denied. file_hash (v7)
-- is the SHA-256 of the whole file as it was then, '' when not known: a Read
-- after an edit is not of the same text.
CREATE TABLE IF NOT EXISTS hook_reads (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT    NOT NULL DEFAULT '',
    ts         INTEGER NOT NULL,
    path_hash  TEXT    NOT NULL CHECK (length(path_hash) = 64),
    bytes      INTEGER NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    ranged     INTEGER NOT NULL DEFAULT 0 CHECK (ranged IN (0, 1)),
    rewritten  INTEGER NOT NULL DEFAULT 0 CHECK (rewritten IN (0, 1)),
    file_hash  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_hook_reads ON hook_reads(session_id, path_hash, id);
CREATE INDEX IF NOT EXISTS idx_hook_reads_ts ON hook_reads(ts);

-- v3. Searches (Grep, Glob, a Bash search) and GraphLume calls, per session,
-- in order: the searches since the last GraphLume call drive the enrich
-- mode's reminder. A label and a time; nothing the agent typed.
CREATE TABLE IF NOT EXISTS hook_searches (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT    NOT NULL DEFAULT '',
    ts         INTEGER NOT NULL,
    kind       TEXT    NOT NULL CHECK (kind IN ('search', 'graph'))
);
CREATE INDEX IF NOT EXISTS idx_hook_searches ON hook_searches(session_id, id);
CREATE INDEX IF NOT EXISTS idx_hook_searches_ts ON hook_searches(ts);

-- v4. One MCP answer whose size can be compared with something: a definition
-- read by symbol (raw_bytes: the most a Read of its file returns) and a part
-- of a kept output read back (raw_bytes: 0, the whole was counted when it was
-- kept). path_hash is hookledger.PathKey of the file, or empty. Never a name or
-- what was asked for.
CREATE TABLE IF NOT EXISTS telemetry_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts          INTEGER NOT NULL,
    source      TEXT    NOT NULL CHECK (source IN ('read_symbol', 'sandbox_query')),
    path_hash   TEXT    NOT NULL DEFAULT '' CHECK (length(path_hash) IN (0, 64)),
    raw_bytes   INTEGER NOT NULL CHECK (raw_bytes >= 0),
    shown_bytes INTEGER NOT NULL CHECK (shown_bytes >= 0)
);
CREATE INDEX IF NOT EXISTS idx_telemetry_events_ts ON telemetry_events(ts);

-- v5. The part of a file one large Read returned: the offset and limit asked
-- for (0: not given) and the SHA-256 of the lines, so the same Read of
-- unchanged lines need not send them again. path_hash as in hook_reads.
CREATE TABLE IF NOT EXISTS hook_shown (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id   TEXT    NOT NULL DEFAULT '',
    ts           INTEGER NOT NULL,
    path_hash    TEXT    NOT NULL CHECK (length(path_hash) = 64),
    first        INTEGER NOT NULL CHECK (first >= 0),
    lines        INTEGER NOT NULL CHECK (lines >= 0),
    content_hash TEXT    NOT NULL CHECK (length(content_hash) = 64),
    bytes        INTEGER NOT NULL CHECK (bytes >= 0)
);
CREATE INDEX IF NOT EXISTS idx_hook_shown ON hook_shown(session_id, path_hash, id);
CREATE INDEX IF NOT EXISTS idx_hook_shown_ts ON hook_shown(ts);

-- v6. One shell result whose repeated lines were left out: its size and what
-- was passed on. raw_bytes is 0 for what was passed on again when the agent
-- ran the command once more. wrapped (v7) is 1 when the command ran under
-- 'hook wrap', whose own row has what it printed already.
CREATE TABLE IF NOT EXISTS hook_repeats (
    id          INTEGER PRIMARY KEY,
    ts          INTEGER NOT NULL,
    raw_bytes   INTEGER NOT NULL,
    shown_bytes INTEGER NOT NULL,
    wrapped     INTEGER NOT NULL DEFAULT 0 CHECK (wrapped IN (0, 1))
);
CREATE INDEX IF NOT EXISTS idx_hook_repeats_ts ON hook_repeats(ts);
`

// OpenHooksDB opens or creates hooks.db. The schema is written only when the
// file does not have it, so an ordinary open takes no write lock. A file from
// a newer build is refused before anything is changed.
//
// busy bounds how long a write waits for another process's: the hook passes a
// few milliseconds, and drops its row rather than make a tool call wait.
func OpenHooksDB(ctx context.Context, path string, busy time.Duration) (*DB, error) {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		if err := createHooksDB(ctx, path, busy); err != nil {
			return nil, err
		}
	}
	return openHooksDB(ctx, path, busy)
}

// newHooksSuffix follows the ledger's name in the name of one being created.
const newHooksSuffix = ".new-"

// createHooksDB makes a hooks.db with its schema beside path and gives it that
// name when it is whole. Created in place, it was a database with no tables
// until the schema was in, and stayed one when the hook, which has a fraction
// of a second, ran out of it on a busy machine.
//
// A link and not a rename: it fails when another process was first, whose
// ledger may already hold rows. Where the file system has no links, the caller
// creates the ledger in place.
func createHooksDB(ctx context.Context, path string, busy time.Duration) error {
	// What a creator that was killed left. A minute is far longer than any
	// creation takes.
	if left, err := filepath.Glob(path + newHooksSuffix + "*"); err == nil {
		for _, p := range left {
			if fi, err := os.Lstat(p); err == nil && time.Since(fi.ModTime()) > time.Minute {
				_ = os.Remove(p)
			}
		}
	}
	tmp := path + newHooksSuffix + rand.Text()
	defer func() {
		for _, ext := range []string{"", "-wal", "-shm", "-journal"} {
			_ = os.Remove(tmp + ext)
		}
	}()
	db, err := openHooksDB(ctx, tmp, busy)
	if err != nil {
		return err
	}
	// Closing moves the schema from the log into the file, which is then all
	// there is of it.
	if err := db.Close(); err != nil {
		return fmt.Errorf("create hooks db %s: %w", path, err)
	}
	if fi, err := os.Lstat(tmp + "-wal"); err == nil && fi.Size() > 0 {
		return fmt.Errorf("create hooks db %s: its log was not written back", path)
	}
	_ = os.Link(tmp, path)
	return nil
}

func openHooksDB(ctx context.Context, path string, busy time.Duration) (*DB, error) {
	db, err := Open(ctx, Options{Path: path, BusyTimeout: busy, SingleConn: true})
	if err != nil {
		return nil, fmt.Errorf("open hooks db %s: %w", path, err)
	}
	if err := migrateHooks(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply hooks schema %s: %w", path, err)
	}
	return db, nil
}

func checkHooksVersion(v int) error {
	if v > HooksSchemaVersion {
		return fmt.Errorf("hooks.db schema is v%d but this build only understands up to v%d; upgrade graphlume", v, HooksSchemaVersion)
	}
	return nil
}

// afterHooksVersionRead, when set by a test, runs between migrateHooks's
// unlocked version check and its write transaction.
var afterHooksVersionRead func()

func migrateHooks(ctx context.Context, db *DB) error {
	// Read without a lock first, so an ordinary open of a current file takes
	// no write lock.
	v, err := depsVersion(ctx, db)
	if err != nil {
		return err
	}
	if v == HooksSchemaVersion {
		return nil
	}
	if err := checkHooksVersion(v); err != nil {
		return err
	}
	if afterHooksVersionRead != nil {
		afterHooksVersionRead()
	}
	// BeginWrite begins IMMEDIATE, so the version read again here cannot
	// change before the commit: another process (a newer build included) may
	// have written the file since the check above.
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if v, err = depsVersion(ctx, tx); err != nil {
		return err
	}
	if v == HooksSchemaVersion {
		return nil
	}
	if err := checkHooksVersion(v); err != nil {
		return err
	}
	// Every statement is IF NOT EXISTS, an upsert, or made only when it is
	// needed under this lock, so two processes that both found no schema both
	// succeed. The version only ever rises.
	if _, err := tx.ExecContext(ctx, HooksSchemaDDL); err != nil {
		return err
	}
	for _, c := range hooksColumns {
		if v == 0 {
			break // the tables were created just now
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.column).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.ExecContext(ctx, `ALTER TABLE `+c.table+` ADD COLUMN `+c.column+` `+c.decl); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (id, version) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET version = excluded.version
		WHERE schema_version.version < excluded.version`, HooksSchemaVersion); err != nil {
		return err
	}
	return tx.Commit()
}

// OpenHooksDBReadOnly opens an existing hooks.db. It never creates one: a
// missing file is an error that wraps fs.ErrNotExist, and so is one with
// nothing in it, which an earlier build could leave: there is no ledger yet.
func OpenHooksDBReadOnly(ctx context.Context, path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open hooks db: %w", err)
	}
	db, err := Open(ctx, Options{Path: path, ReadOnly: true, SingleConn: true})
	if err != nil {
		return nil, fmt.Errorf("open hooks db %s: %w", path, err)
	}
	v, err := depsVersion(ctx, db)
	if err == nil {
		err = checkHooksVersion(v)
	}
	// v1 has hook_rewrites, which is all a reader needs; the v2 tables are
	// read through queries that treat a missing table as "nothing recorded".
	if err == nil && v < 1 {
		var n int
		if err = db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err == nil {
			if err = fmt.Errorf("hooks.db has no readable schema (v%d)", v); n == 0 {
				err = fmt.Errorf("hooks.db has no schema yet: %w", fs.ErrNotExist)
			}
		}
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
