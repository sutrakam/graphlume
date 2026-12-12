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
	if err := checkConn(ctx, conn, c.want); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func (c *checkedConnector) Driver() driver.Driver { return c.base.Driver() }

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
