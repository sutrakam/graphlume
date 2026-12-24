package store

import (
	"context"
	"database/sql"
	"errors"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// needsRollback reports whether err is SQLite refusing a read-only open
// because a process that died in a transaction left its rollback journal: the
// journal has to be played back first, which a mode=ro connection may not do.
// An index is in WAL mode, where a reader needs no such step, but a file not
// yet switched to it (one copied or pulled, or killed during the switch) is
// not.
func needsRollback(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_READONLY_ROLLBACK
}

// rollBackDeadTransaction undoes the transaction a dead process left in the
// file at path. It is what SQLite does on the first read of any connection
// that may write: it takes the exclusive lock first, so a journal of a process
// that is still running is never touched, and nothing committed changes.
func rollBackDeadTransaction(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var n int
	return db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n)
}
