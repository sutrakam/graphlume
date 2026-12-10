package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// The v1 schema as v1.1.0-dev shipped it, so the upgrade is tested from the
// real starting point and not from whatever the current DDL says.
const hooksV1DDL = `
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
CREATE TABLE IF NOT EXISTS schema_version (id INTEGER PRIMARY KEY CHECK (id = 1), version INTEGER NOT NULL);
INSERT INTO schema_version (id, version) VALUES (1, 1);
`

func TestHooksV1FileUpgradesToV2(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "hooks.db")
	db, err := Open(ctx, Options{Path: path, SingleConn: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, hooksV1DDL); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	// A v1 file is still readable by a v2 build: `gain` and `doctor` open it
	// read-only before any hook has written to it.
	ro, err := OpenHooksDBReadOnly(ctx, path)
	if err != nil {
		t.Fatalf("read-only open of a v1 ledger: %v", err)
	}
	_ = ro.Close()

	rw, err := OpenHooksDB(ctx, path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer rw.Close()
	var n, v int
	if err := rw.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('hook_focus','hook_reads')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("new tables: %d, %v", n, err)
	}
	if err := rw.QueryRowContext(ctx, `SELECT version FROM schema_version WHERE id = 1`).Scan(&v); err != nil || v != HooksSchemaVersion {
		t.Fatalf("version %d, %v", v, err)
	}
}
