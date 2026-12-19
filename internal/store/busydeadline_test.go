package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// heldWriteLock opens a second handle on path, as another process would, and
// holds the write lock on it until the returned function is called.
func heldWriteLock(t *testing.T, path string) (release func()) {
	t.Helper()
	other, err := Open(context.Background(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := other.BeginWrite(context.Background())
	if err != nil {
		_ = other.Close()
		t.Fatal(err)
	}
	done := false
	release = func() {
		if done {
			return
		}
		done = true
		_ = tx.Rollback()
		_ = other.Close()
	}
	t.Cleanup(release)
	return release
}

// A write whose context has a deadline waits for the write lock no longer
// than that deadline, whatever the store's busy timeout, and so does every
// write after it.
//
// The first such write always did. It also had its connection replaced, and
// the replacement was opened with PRAGMA auto_vacuum=INCREMENTAL in its DSN,
// which on an index that is already incremental is a write transaction the
// driver runs with no context: every later write on the store waited the
// whole busy timeout (10 s by default) for the other process, deadline or
// not, and then failed with SQLITE_BUSY instead of the context's error.
func TestWriteLockWaitEndsAtTheContextDeadline(t *testing.T) {
	const busy, deadline = 6 * time.Second, 300 * time.Millisecond
	// Well under the busy timeout, well over the deadline: the bound a
	// loaded machine still meets.
	const limit = 3 * time.Second

	writes := []struct {
		name  string
		write func(ctx context.Context, db *DB) error
	}{
		{"BeginWrite", func(ctx context.Context, db *DB) error {
			tx, err := db.BeginWrite(ctx)
			if err == nil {
				_ = tx.Rollback()
			}
			return err
		}},
		{"ExecWrite", func(ctx context.Context, db *DB) error {
			_, err := db.ExecWrite(ctx, `INSERT INTO t (v) VALUES (1)`)
			return err
		}},
		{"BeginPass", func(ctx context.Context, db *DB) error {
			_, p, err := db.BeginPass(ctx)
			if err == nil {
				_ = p.Rollback(ctx)
			}
			return err
		}},
		{"Migrate", func(ctx context.Context, db *DB) error {
			_, err := Migrate(ctx, db.DB, func() int64 { return 0 })
			return err
		}},
	}

	db, path := passStore(t, busy)
	release := heldWriteLock(t, path)
	// Twice round: the second round runs on connections opened while the
	// lock was held.
	for round := 1; round <= 2; round++ {
		for _, tc := range writes {
			ctx, cancel := context.WithTimeout(context.Background(), deadline)
			began := time.Now()
			err := tc.write(ctx, db)
			waited := time.Since(began)
			cancel()
			if err == nil {
				t.Fatalf("round %d, %s: the write went through while another handle held the write lock", round, tc.name)
			}
			if waited > limit {
				t.Errorf("round %d, %s: waited %v behind the write lock with a %v deadline (busy timeout %v): %v",
					round, tc.name, waited.Round(time.Millisecond), deadline, busy, err)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("round %d, %s: error %v does not name the deadline", round, tc.name, err)
			}
		}
	}

	// The writer waits the store's busy timeout again afterwards: a write
	// with no deadline gets the lock once it is free.
	release()
	if err := insertRow(context.Background(), db, 7, true); err != nil {
		t.Fatalf("a write after the lock was released: %v", err)
	}
	var ms int
	if err := db.ScanWrite(context.Background(), `PRAGMA busy_timeout`, nil, &ms); err != nil {
		t.Fatal(err)
	}
	if want := int(busy / time.Millisecond); ms != want {
		t.Errorf("the writer's busy_timeout is %d ms after bounded waits, want %d", ms, want)
	}
}

// Opening an index another process is writing does not wait for that write:
// nothing a new connection does to an index that already has its
// database-level settings needs the write lock.
func TestOpenDoesNotWaitForAnotherWriter(t *testing.T) {
	const busy = 6 * time.Second
	_, path := passStore(t, busy)
	heldWriteLock(t, path)

	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"writer pool", Options{Path: path, BusyTimeout: busy}},
		{"single connection", Options{Path: path, BusyTimeout: busy, SingleConn: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			began := time.Now()
			db, err := Open(context.Background(), tc.opts)
			waited := time.Since(began)
			if err != nil {
				t.Fatalf("open while another handle writes: %v (after %v)", err, waited.Round(time.Millisecond))
			}
			defer func() { _ = db.Close() }()
			if waited > 3*time.Second {
				t.Errorf("open waited %v for another handle's write (busy timeout %v)", waited.Round(time.Millisecond), busy)
			}
			var n int
			if err := db.QueryRowContext(context.Background(), `SELECT count(*) FROM t`).Scan(&n); err != nil {
				t.Errorf("read on the store opened beside a writer: %v", err)
			}
		})
	}
}

// The database-level settings still reach the file: a new index is created
// incremental and in WAL, an index made without auto-vacuum keeps the
// connection's request for it (so a VACUUM rebuilds it incremental, as
// 'graphlume index compact' does), and one not yet in WAL is switched.
func TestDatabasePragmasStillApply(t *testing.T) {
	ctx := context.Background()
	modes := func(t *testing.T, db *DB) (autoVacuum int, journal string) {
		t.Helper()
		if err := db.ScanWrite(ctx, `PRAGMA auto_vacuum`, nil, &autoVacuum); err != nil {
			t.Fatal(err)
		}
		if err := db.ScanWrite(ctx, `PRAGMA journal_mode`, nil, &journal); err != nil {
			t.Fatal(err)
		}
		return autoVacuum, journal
	}

	for _, single := range []bool{false, true} {
		name := "writer pool"
		if single {
			name = "single connection"
		}
		t.Run("new index, "+name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "index.db")
			db, err := Open(ctx, Options{Path: path, SingleConn: single})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if _, err := db.ExecWrite(ctx, `CREATE TABLE t (v INTEGER)`); err != nil {
				t.Fatal(err)
			}
			if av, j := modes(t, db); av != 2 || j != "wal" {
				t.Errorf("a new index has auto_vacuum = %d, journal_mode = %q; want 2 (incremental), wal", av, j)
			}
		})

		t.Run("index without auto-vacuum or WAL, "+name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "index.db")
			raw, err := sql.Open("sqlite", "file:"+path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := raw.Exec(`CREATE TABLE t (v INTEGER)`); err != nil {
				t.Fatal(err)
			}
			_ = raw.Close()

			db, err := Open(ctx, Options{Path: path, SingleConn: single})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if av, j := modes(t, db); av != 0 || j != "wal" {
				t.Fatalf("opened: auto_vacuum = %d, journal_mode = %q; want 0 (kept), wal", av, j)
			}
			if _, err := db.ExecWrite(ctx, `VACUUM`); err != nil {
				t.Fatal(err)
			}
			if av, _ := modes(t, db); av != 2 {
				t.Errorf("auto_vacuum = %d after VACUUM, want 2: the connection no longer asks for incremental", av)
			}
		})
	}
}

// A context cancelled while a write waits for the lock ends the wait too.
func TestWriteLockWaitEndsWhenTheContextIsCancelled(t *testing.T) {
	const busy = 6 * time.Second
	db, path := passStore(t, busy)
	heldWriteLock(t, path)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	began := time.Now()
	tx, err := db.BeginWrite(ctx)
	waited := time.Since(began)
	if err == nil {
		_ = tx.Rollback()
		t.Fatal("the write went through while another handle held the write lock")
	}
	if waited > 3*time.Second {
		t.Fatalf("waited %v behind the write lock after the context was cancelled at 200ms (busy timeout %v)", waited, busy)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v does not name the cancellation", err)
	}
}

// With no deadline the wait is the store's busy timeout, as before, and a
// lock released within it is taken.
func TestWriteLockWaitWithoutDeadlineUsesTheBusyTimeout(t *testing.T) {
	db, path := passStore(t, 5*time.Second)
	release := heldWriteLock(t, path)
	time.AfterFunc(400*time.Millisecond, release)
	if err := insertRow(context.Background(), db, 1, true); err != nil {
		t.Fatalf("a write with no deadline did not wait for the lock: %v", err)
	}

	// A deadline later than the release is no reason to give up early.
	release2 := heldWriteLock(t, path)
	time.AfterFunc(400*time.Millisecond, release2)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := insertRow(ctx, db, 2, true); err != nil {
		t.Fatalf("a write whose deadline outlasts the holder did not get the lock: %v", err)
	}
}
