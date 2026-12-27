package cli

import (
	stdctx "context"
	"database/sql"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// openWritable opens the index for a command that may modify it, bringing the
// schema up to date first.
//
// Running migrations only in `graphlume init` would leave every other command opening
// the database and using it as-is, so upgrading the binary would leave existing users
// on their old schema forever: new tables would be missing and new indexes would
// never be created. The failure would surface far from its cause — a raw
// "no such table: table_accesses" from inside a query — so the schema is
// asserted at the single point where the database is opened.
//
// Migrate is idempotent and checksum-verified, so this is a no-op once the
// index is current. An index that does have migrations pending is upgraded
// as `graphlume migrate` upgrades it: under the index lock, after a copy of
// it is made (migrateOpened).
//
// The index must be this machine's (indextrust.go). One an earlier GraphLume
// built here is checked and stamped after its schema is brought up to date.
// Any other is refused, as openReadOnly refuses it, and left where it is: a
// command that adds to an index has nothing to put in place of one it sets
// aside. A command that builds the index opens it with openForBuild.
func openWritable(ctx stdctx.Context, g *Global, path string) (*store.DB, error) {
	return openWritableIndex(ctx, g, path, false)
}

// openForBuild is openWritable for a command that builds the index from the
// source (index, watch, system index). An index this machine did not build is
// set aside and a new, empty one is created in its place, so the build keeps
// none of its rows.
func openForBuild(ctx stdctx.Context, g *Global, path string) (*store.DB, error) {
	return openWritableIndex(ctx, g, path, true)
}

func openWritableIndex(ctx stdctx.Context, g *Global, path string, replaceForeign bool) (*store.DB, error) {
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		return nil, err
	}
	legacy := false
	if trustGated(ctx, path) {
		v, why, err := assessIndex(ctx, db, path)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		switch v {
		case trustLegacy:
			legacy = true
		case trustForeign:
			if !replaceForeign {
				_ = db.Close()
				return nil, &untrustedIndexError{Path: path, Why: why}
			}
			if db, err = replaceForeignIndex(ctx, g, db, path, why); err != nil {
				return nil, err
			}
		}
	}
	applied, err := migrateOpened(ctx, db, path)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if len(applied) > 0 {
		g.Log().Info("upgraded index schema", "migrations", applied)
	}
	if legacy {
		if err := admitLegacyIndex(ctx, path); err != nil {
			why := failedLegacyChecks(err)
			if !replaceForeign {
				_ = db.Close()
				return nil, &untrustedIndexError{Path: path, Why: why}
			}
			if db, err = replaceForeignIndex(ctx, g, db, path, why); err != nil {
				return nil, err
			}
			if _, err := store.Migrate(ctx, db.Writer(), time.Now().Unix); err != nil {
				_ = db.Close()
				return nil, err
			}
		} else {
			g.Log().Info("checked and accepted the index an earlier GraphLume built on this machine", "path", path)
			return db, nil
		}
	}
	if legacy || len(applied) > 0 {
		// Created, replaced or upgraded here, and stamped: what admitted an
		// older build's index at this path must not admit a later file.
		if err := forgetLegacyIndex(ctx, path); err != nil {
			g.Log().Warn("could not record that the index is stamped", "path", path, "error", err)
		}
	}
	return db, nil
}

// replaceForeignIndex closes db, sets the foreign index at path aside and
// opens a new, empty database there (stamped when it is migrated).
func replaceForeignIndex(ctx stdctx.Context, g *Global, db *store.DB, path, why string) (*store.DB, error) {
	_ = db.Close()
	aside, err := setAsideForeignIndex(path)
	if err != nil {
		return nil, err
	}
	g.Log().Warn("the index was not built on this machine and was set aside; a new one is built from the source",
		"reason", why, "path", path, "set_aside_as", aside)
	return store.Open(ctx, store.Options{Path: path})
}

// openReadOnly opens the index for a command that only queries it.
//
// Read-only commands deliberately do not migrate: a query must never mutate
// the user's index, and the database is opened read-only so it could not
// anyway. They report the mismatch and name the fix instead.
//
// An index this machine did not build is refused (indextrust.go).
func openReadOnly(ctx stdctx.Context, path string) (*store.DB, error) {
	db, err := openReadOnlyUnchecked(ctx, path)
	if err != nil {
		return nil, err
	}
	return guardOpened(ctx, db, path, func() (*store.DB, error) { return openReadOnlyUnchecked(ctx, path) })
}

func openReadOnlyUnchecked(ctx stdctx.Context, path string) (*store.DB, error) {
	db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	if err := store.CheckVersion(ctx, db.DB); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// openReadOnlySingle is openReadOnly with one connection, for a process that
// asks one question and exits. Its caller reads one result at a time.
func openReadOnlySingle(ctx stdctx.Context, path string) (*store.DB, error) {
	return openReadOnlySingleWithBusy(ctx, path, 0)
}

// openReadOnlySingleWithBusy is openReadOnlySingle with an explicit SQLite
// busy_timeout. Latency-sensitive callers such as the Claude Code hook pass a
// short timeout so a checkpoint or lock never stalls a tool call.
func openReadOnlySingleWithBusy(ctx stdctx.Context, path string, busy time.Duration) (*store.DB, error) {
	open := func() (*store.DB, error) { return openReadOnlySingleUnchecked(ctx, path, busy) }
	db, err := open()
	if err != nil {
		return nil, err
	}
	return guardOpened(ctx, db, path, open)
}

func openReadOnlySingleUnchecked(ctx stdctx.Context, path string, busy time.Duration) (*store.DB, error) {
	db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true, SingleConn: true, FastReadOnly: true, BusyTimeout: busy})
	if err != nil {
		return nil, err
	}
	if err := store.CheckVersion(ctx, db.DB); err != nil {
		_ = db.Close()
		if store.IsCorrupt(err) {
			return nil, &store.ErrCorrupt{Path: path, Cause: err}
		}
		return nil, err
	}
	return db, nil
}

// openPlaceholder creates an empty, migrated schema at path, for a server
// that has to exist before the project's index does. See serve_noindex.go.
//
// It is here, and not beside its one caller, because this file is the only
// place in the package allowed to open the store: the schema version is
// asserted at every door or it is asserted at none. The path is always in a
// temporary directory the caller removes, never in the project. Unlike
// openWritable it logs nothing, since "upgraded index schema" would describe
// an index the user does not have.
func openPlaceholder(ctx stdctx.Context, path string) (*store.DB, error) {
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		return nil, err
	}
	if _, err := store.Migrate(ctx, db.Writer(), time.Now().Unix); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// stdSQLNamed is sql.Named, kept here so query commands bind a named
// parameter without importing database/sql themselves: this file is the one
// door to the store in this package.
func stdSQLNamed(name string, value any) any { return sql.Named(name, value) }

// openWritableCurrent opens the index for writing WITHOUT migrating it, and
// refuses one whose schema is not this build's.
//
// For a long-running process that writes on the user's behalf in the
// background (serve's edit check): upgrading the schema there would change
// the user's index in the middle of an agent's request, unannounced. The
// mismatch is returned for the caller to report, and 'graphlume migrate'
// stays the one place an upgrade happens.
//
// Like openReadOnly it refuses an index this machine did not build.
func openWritableCurrent(ctx stdctx.Context, path string) (*store.DB, error) {
	open := func() (*store.DB, error) {
		db, err := store.Open(ctx, store.Options{Path: path})
		if err != nil {
			return nil, err
		}
		if err := store.CheckVersion(ctx, db.DB); err != nil {
			_ = db.Close()
			return nil, err
		}
		return db, nil
	}
	db, err := open()
	if err != nil {
		return nil, err
	}
	return guardOpened(ctx, db, path, open)
}

// openReadOnlyAnyVersion opens an index read-only at whatever schema and
// without the trust check, for a caller that only counts what is there and
// treats a table it cannot read as empty: clean's report of the human data it
// is about to delete must count an older or foreign index's rows too, and
// refusing to open one would report nothing to lose.
func openReadOnlyAnyVersion(ctx stdctx.Context, path string) (*store.DB, error) {
	return store.Open(ctx, store.Options{Path: path, ReadOnly: true})
}

// openCandidateSingle opens, with one connection, a candidate index this
// process has just built beside the installed one, to write into it before it
// is installed (the human tables carried across). It was built at this
// build's schema; one that is not is refused rather than written to.
func openCandidateSingle(ctx stdctx.Context, path string) (*store.DB, error) {
	db, err := store.Open(ctx, store.Options{Path: path, SingleConn: true})
	if err != nil {
		return nil, err
	}
	if err := store.CheckVersion(ctx, db.DB); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// openForTrustCheck opens an index read-only, at whatever schema, without the
// trust check, for the check itself (setAsideIfForeign).
func openForTrustCheck(ctx stdctx.Context, path string) (*store.DB, error) {
	return store.Open(ctx, store.Options{Path: path, ReadOnly: true})
}

// stampIndexFile stamps the index at path with this machine's key, after it
// was checked: a pulled index about to be installed, or one an earlier
// GraphLume built here. Its log is folded into the file, since installIndex
// renames the file alone.
func stampIndexFile(ctx stdctx.Context, path string) error {
	key, err := machineIndexKey()
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		return err
	}
	if err := store.WriteStamp(ctx, db.DB, key); err != nil {
		_ = db.Close()
		return err
	}
	_, _ = db.ExecWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return db.Close()
}

// clearIndexStamp drops the stamp from a copy of the index that leaves the
// machine (an export, a snapshot): it is valid only here.
func clearIndexStamp(ctx stdctx.Context, path string) error {
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		return err
	}
	if err := store.ClearStamp(ctx, db.DB); err != nil {
		_ = db.Close()
		return err
	}
	_, _ = db.ExecWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return db.Close()
}

// openScratchMemory opens a private, empty in-memory database, for asking
// what this build's SQLite supports (its version, FTS5). It holds no index,
// so there is no schema version to assert.
func openScratchMemory(ctx stdctx.Context) (*store.DB, error) {
	return store.Open(ctx, store.Options{})
}

// openMigratedMemory opens a private in-memory database at this build's
// schema, the reference a downloaded index is compared against.
func openMigratedMemory(ctx stdctx.Context) (*store.DB, error) {
	db, err := store.Open(ctx, store.Options{})
	if err != nil {
		return nil, err
	}
	if _, err := store.Migrate(ctx, db.Writer(), time.Now().Unix); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// checkpointForBackup folds an index's write-ahead log into its main file so a
// copy or rename of that file holds the whole index. It skips the version
// check on purpose: the caller is setting aside an index it is about to
// replace, which may be from an older or newer build, and refusing to read it
// would leave its -wal behind. Best effort; a database that does not open is
// set aside as it is.
func checkpointForBackup(ctx stdctx.Context, path string) {
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		return
	}
	// On the writer connection: a checkpoint takes the write lock, and the
	// reader pool is for reads.
	_, _ = db.ExecWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	_ = db.Close()
}
