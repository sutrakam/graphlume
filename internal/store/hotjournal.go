package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"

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
// that is still running is never touched, and nothing committed changes. Open
// has refused a journal that is a link or names another file before this runs.
func rollBackDeadTransaction(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+uriPath(path)+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var n int
	return db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n)
}

// journalMagic ends a rollback journal that names a super-journal, as it
// starts every journal.
const journalMagic = "\xd9\xd5\x05\xf9\x20\xa1\x63\xd7"

// refuseForeignJournal refuses the database at path when its rollback journal
// is not a plain file or names a super-journal, the file SQLite uses to commit
// several attached databases together. Playing such a journal back can delete
// the file it names, and a repository can commit an index with a journal of its
// own making. SQLite limits that to a file with a super-journal's name (-mj and
// nine hex digits) that lists this very journal; here no name is accepted,
// whatever the SQLite version does, since GraphLume attaches no database and
// so never writes one.
func refuseForeignJournal(path string) error {
	journal := path + "-journal"
	fi, err := os.Lstat(journal)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check the index's journal: %w", err)
	}
	refused := fmt.Errorf("%s was not written by GraphLume and is not opened: delete it and the index beside it, then run graphlume index", journal)
	if !fi.Mode().IsRegular() {
		return refused
	}
	f, err := os.Open(journal) //nolint:gosec // beside the index the caller opens
	if errors.Is(err, os.ErrNotExist) {
		return nil // its writer has just committed
	}
	if err != nil {
		return fmt.Errorf("check the index's journal: %w", err)
	}
	defer func() { _ = f.Close() }()
	if fi, err = f.Stat(); err != nil {
		return fmt.Errorf("check the index's journal: %w", err)
	}
	// A journal of 16 bytes or fewer has no room for a name.
	if fi.Size() <= 16 {
		return nil
	}
	end := make([]byte, len(journalMagic))
	if _, err := f.ReadAt(end, fi.Size()-int64(len(end))); err != nil {
		if errors.Is(err, io.EOF) {
			return nil // truncated since: its writer has just committed
		}
		return fmt.Errorf("check the index's journal: %w", err)
	}
	if string(end) == journalMagic {
		return refused
	}
	return nil
}
