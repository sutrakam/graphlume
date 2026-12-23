package store

import (
	"database/sql"
	"errors"
	"fmt"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// QueryLimits are SQLite limits for one connection while it runs a query
// GraphLume did not write (the query tool's SELECT).
//
// The timeout on such a query is enforced by sqlite3_interrupt, which SQLite
// checks between virtual-machine operations, never inside one. A single
// function call that builds a huge value (randomblob(900000000), a printf
// width, a string doubled in a recursive query) therefore runs, and holds its
// memory, for as long as it takes. A length limit makes SQLite refuse such a
// value before it allocates it, whatever function builds it.
type QueryLimits struct {
	// ValueBytes bounds every string, blob and row SQLite builds or reads
	// (SQLITE_LIMIT_LENGTH).
	ValueBytes int
	// Columns bounds the columns of a result (SQLITE_LIMIT_COLUMN), so one
	// row cannot hold many values of ValueBytes each.
	Columns int
}

// LimitConn applies l to conn and returns a function that puts the previous
// limits back. The limits belong to the connection, so the caller must
// restore them, or discard the connection, before it returns to the pool.
func LimitConn(conn *sql.Conn, l QueryLimits) (restore func() error, err error) {
	prevLen, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, l.ValueBytes)
	if err != nil {
		return nil, fmt.Errorf("set the length limit: %w", err)
	}
	prevCols, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_COLUMN, l.Columns)
	if err != nil {
		_, _ = sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, prevLen)
		return nil, fmt.Errorf("set the column limit: %w", err)
	}
	return func() error {
		_, lerr := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, prevLen)
		_, cerr := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_COLUMN, prevCols)
		return errors.Join(lerr, cerr)
	}, nil
}

// IsTooBig reports whether err is SQLite refusing a string, blob or row over
// the connection's length limit (SQLITE_TOOBIG).
func IsTooBig(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code()&0xff == sqlite3.SQLITE_TOOBIG
}
