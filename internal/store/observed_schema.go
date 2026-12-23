package store

import (
	"context"
	"fmt"
	"os"
)

// ObservedSchemaDDL defines .graphlume/observed.db, the calls a profile saw
// at run time.
//
// It is a file of its own, as deps.db is: a profile describes one run of the
// program, an index describes one commit, and an index is rebuilt and
// replaced while the profile should outlive both until the next import
// replaces it. A row names its two ends as the profiler printed them (name and
// source file), never as index ids, so a rebuilt index re-resolves them.
const ObservedSchemaDDL = `
CREATE TABLE IF NOT EXISTS observed_calls (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    source        TEXT    NOT NULL CHECK (source IN ('pprof', 'cprofile', 'cpuprofile')),
    caller_name   TEXT    NOT NULL,
    caller_file   TEXT    NOT NULL DEFAULT '',
    callee_name   TEXT    NOT NULL,
    callee_file   TEXT    NOT NULL DEFAULT '',
    calls         INTEGER NOT NULL DEFAULT 0 CHECK (calls >= 0),
    weight        INTEGER NOT NULL DEFAULT 0 CHECK (weight >= 0),
    imported_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_observed_callee ON observed_calls(callee_name);
`

// InitObservedDB opens or creates observed.db and applies its schema.
func InitObservedDB(ctx context.Context, path string) (*DB, error) {
	db, err := Open(ctx, Options{Path: path, SingleConn: true})
	if err != nil {
		return nil, fmt.Errorf("open observed db %s: %w", path, err)
	}
	if _, err := db.ExecWrite(ctx, ObservedSchemaDDL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply observed schema %s: %w", path, err)
	}
	return db, nil
}

// OpenObservedDBReadOnly opens an existing observed.db. A missing file is an
// error wrapping os.ErrNotExist; it never creates one.
func OpenObservedDBReadOnly(ctx context.Context, path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open observed db %s: %w", path, err)
	}
	db, err := Open(ctx, Options{Path: path, ReadOnly: true, SingleConn: true})
	if err != nil {
		return nil, fmt.Errorf("open observed db %s: %w", path, err)
	}
	return db, nil
}
