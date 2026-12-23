package store

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
)

// pragmaWant is what every connection of a pool must report once the DSN
// pragmas have run on it (see connectionPragmas).
type pragmaWant struct {
	foreignKeys bool // foreign_keys = 1
	busyMillis  int  // busy_timeout, in milliseconds
	hardened    bool // trusted_schema = 0, cell_size_check = 1
	wal         bool // journal_mode = wal (writable on-disk connections)
	// database marks a connection that gives the file its database-level
	// settings as it is created (applyDatabasePragmas): the writer pool's,
	// or a writable single-connection store's. Never a reader pool's.
	database bool
}

// wantFor is the check for a pool opened with opts. wal is set for a
// connection whose DSN switches the file to WAL.
func wantFor(opts Options, wal bool) pragmaWant {
	return pragmaWant{
		foreignKeys: !opts.FastReadOnly,
		busyMillis:  busyMillis(opts),
		hardened:    true,
		wal:         wal,
	}
}

// withDatabase is w for a connection that also sets the file's
// database-level settings as it is created.
func (w pragmaWant) withDatabase() pragmaWant {
	w.database = true
	return w
}

// ErrPragmaNotApplied is a new connection on which a DSN pragma did not take
// effect. The connection is closed and never handed to the pool.
type ErrPragmaNotApplied struct {
	Pragma string
	Got    string
	Want   string
}

func (e *ErrPragmaNotApplied) Error() string {
	msg := fmt.Sprintf("a new SQLite connection reports %s = %s, want %s; the connection was refused", e.Pragma, e.Got, e.Want)
	if e.Pragma == "foreign_keys" {
		msg += ": with foreign keys off ON DELETE CASCADE would silently not fire and the graph would accumulate dangling rows"
	}
	return msg
}

// checkedConnector checks every connection when it is created, before the
// pool can use it.
//
// SQLite pragmas are per connection, so a setting applied to one connection
// says nothing about the others (see connectionPragmas). Checking each
// connection as it is opened covers all of them, the ones a pool opens long
// after Open (a reader is replaced after its lifetime, or reopened after
// RecycleIdle) included, and costs a few flag reads per connection instead of
// filling the whole pool at Open to sample it.
type checkedConnector struct {
	base driver.Connector
	want pragmaWant
}

func (c *checkedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if c.want.database {
		if err := applyDatabasePragmas(ctx, conn); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	if err := checkConn(ctx, conn, c.want); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func (c *checkedConnector) Driver() driver.Driver { return c.base.Driver() }

// applyDatabasePragmas gives the file behind a new writable connection its
// two database-level settings, in this order: auto_vacuum=INCREMENTAL, then
// journal_mode=WAL (switching a new file to WAL writes its first page, and
// from then on auto_vacuum can no longer be chosen).
//
// Each is set only when the file does not report it already. On a file that
// is already incremental, SQLite runs PRAGMA auto_vacuum=INCREMENTAL as a
// write transaction, so a connection opened while another process was
// writing waited for the write lock: the whole busy timeout, whatever the
// caller's deadline, because the driver runs DSN pragmas without a context.
// A write that hit its deadline has its connection replaced, so every later
// write on that store waited that long again, and then failed. Reading the
// two settings takes no lock, and what does need one (a file not yet in WAL)
// runs here under ctx, where the wait ends at the caller's deadline.
func applyDatabasePragmas(ctx context.Context, conn driver.Conn) error {
	q, ok := conn.(driver.QueryerContext)
	if !ok {
		return errors.New("the SQLite driver connection cannot run queries; its pragmas cannot be set")
	}
	e, ok := conn.(driver.ExecerContext)
	if !ok {
		return errors.New("the SQLite driver connection cannot run statements; its pragmas cannot be set")
	}
	mode, err := pragmaValue(ctx, q, "auto_vacuum")
	if err != nil {
		return fmt.Errorf("read PRAGMA auto_vacuum: %w", err)
	}
	if mode != "2" {
		if _, err := e.ExecContext(ctx, "PRAGMA "+newDatabasePragma, nil); err != nil {
			return fmt.Errorf("PRAGMA %s: %w", newDatabasePragma, err)
		}
	}
	journal, err := pragmaValue(ctx, q, "journal_mode")
	if err != nil {
		return fmt.Errorf("read PRAGMA journal_mode: %w", err)
	}
	if !strings.EqualFold(journal, "wal") {
		// A query, not a statement: the pragma answers with the mode.
		if _, err := pragmaValue(ctx, q, "journal_mode = WAL"); err != nil {
			return fmt.Errorf("PRAGMA journal_mode = WAL: %w", err)
		}
	}
	return nil
}

// checkConn reads back the pragmas want names on one driver connection.
// None of them reads the schema.
func checkConn(ctx context.Context, conn driver.Conn, want pragmaWant) error {
	q, ok := conn.(driver.QueryerContext)
	if !ok {
		return errors.New("the SQLite driver connection cannot run queries; its pragmas cannot be checked")
	}
	expect := func(pragma, wantVal string) error {
		got, err := pragmaValue(ctx, q, pragma)
		if err != nil {
			return fmt.Errorf("read PRAGMA %s: %w", pragma, err)
		}
		if !strings.EqualFold(got, wantVal) {
			return &ErrPragmaNotApplied{Pragma: pragma, Got: got, Want: wantVal}
		}
		return nil
	}
	if want.foreignKeys {
		if err := expect("foreign_keys", "1"); err != nil {
			return err
		}
	}
	if err := expect("busy_timeout", itoa(want.busyMillis)); err != nil {
		return err
	}
	if want.hardened {
		if err := expect("trusted_schema", "0"); err != nil {
			return err
		}
		if err := expect("cell_size_check", "1"); err != nil {
			return err
		}
	}
	if want.wal {
		if err := expect("journal_mode", "wal"); err != nil {
			return err
		}
	}
	return nil
}

// pragmaValue runs "PRAGMA name" and returns its one value as text.
func pragmaValue(ctx context.Context, q driver.QueryerContext, name string) (string, error) {
	rows, err := q.QueryContext(ctx, "PRAGMA "+name, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	dest := make([]driver.Value, len(rows.Columns()))
	if len(dest) == 0 {
		return "", errors.New("no column")
	}
	if err := rows.Next(dest); err != nil {
		if errors.Is(err, io.EOF) {
			return "", errors.New("no row")
		}
		return "", err
	}
	switch v := dest[0].(type) {
	case []byte:
		return string(v), nil
	case string:
		return v, nil
	default:
		return fmt.Sprint(v), nil
	}
}
