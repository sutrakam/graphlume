package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"modernc.org/sqlite"
)

// TestForeignKeysOnEveryConnection guards against a data-integrity
// bug that only soak testing reveals.
//
// SQLite pragmas are per-connection. Running
// `db.ExecContext(ctx, "PRAGMA foreign_keys = ON") borrows ONE
// connection from the pool, sets the pragma on it, and returns it. The rest of
// the pool runs with foreign keys off, so ON DELETE CASCADE silently does not
// fire — and a verification that follows reuses the connection it just
// configured, so it always passes.
//
// Measured impact without the fix: 62 of 64 sampled connections had foreign keys
// off, and a 30-second concurrent soak produced 1,010 dangling symbols and 505
// orphaned FTS rows.
//
// The test samples far more goroutines than the pool holds, because a
// single-connection check is exactly what fails to catch it.
func TestForeignKeysOnEveryConnection(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"on_disk", Options{Path: filepath.Join(t.TempDir(), "fk.db")}},
		{"in_memory", Options{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := Open(ctx, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			const samples = 64
			var (
				wg  sync.WaitGroup
				mu  sync.Mutex
				off int
			)
			for i := 0; i < samples; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var fk int
					if err := db.QueryRowContext(ctx,
						`SELECT foreign_keys FROM pragma_foreign_keys`).Scan(&fk); err != nil {
						return
					}
					if fk != 1 {
						mu.Lock()
						off++
						mu.Unlock()
					}
				}()
			}
			wg.Wait()

			if off > 0 {
				t.Fatalf("%d/%d connections have foreign_keys OFF; cascades would silently not fire", off, samples)
			}
		})
	}
}

// TestCascadeFiresUnderConcurrency is the behavioural counterpart: it proves
// the pragma is not merely reported as on, but actually enforced, on whichever
// connection a delete happens to land on.
func TestCascadeFiresUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "cascade.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}

	// Seed several runs, then delete them from many goroutines so the deletes
	// spread across the pool.
	const runs = 24
	for i := 1; i <= runs; i++ {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO index_runs(id, status, started_unix) VALUES(?, 'indexing', 0)`, i); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO files(id, index_run_id, path, content_hash) VALUES(?,?,?,'h')`,
			i, i, "f.go"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO symbols(index_run_id, file_id, kind, name, fqn, confidence, source)
			 VALUES(?,?, 'function', 'A', 'pkg.A', 'high', 'source_code')`, i, i); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	for i := 1; i <= runs; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_, _ = db.ExecContext(ctx, `DELETE FROM index_runs WHERE id = ?`, id)
		}(i)
	}
	wg.Wait()

	for _, table := range []string{"files", "symbols"} {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s has %d orphaned rows after cascade delete; foreign keys were off on some connection", table, n)
		}
	}
}

func TestFastReadOnlyEnforcesReadOnlyAndSingleConn(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ro.db")
	wdb, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(ctx, wdb.DB, func() int64 { return 0 }); err != nil {
		_ = wdb.Close()
		t.Fatal(err)
	}
	_ = wdb.Close()

	// Set only FastReadOnly: Open must still enforce ReadOnly and SingleConn.
	rdb, err := Open(ctx, Options{Path: path, FastReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rdb.Close() }()

	if _, err := rdb.ExecContext(ctx, `INSERT INTO index_runs(id, status, started_unix) VALUES(99, 'indexing', 0)`); err == nil {
		t.Fatal("FastReadOnly allowed write without ReadOnly explicitly set")
	}
	if got := rdb.Stats().MaxOpenConnections; got != 1 {
		t.Errorf("MaxOpenConnections = %d, want 1", got)
	}
}

// No connection set journal_size_limit, so a WAL that grew during a large
// write stayed that size on disk (README M11). It is a per-connection pragma,
// so it is checked across more borrows than the pool holds.
func TestJournalSizeLimitOnEveryWritableConnection(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "j.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const samples = 32
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		bad []int64
	)
	for i := 0; i < samples; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var n int64
			if err := db.QueryRowContext(ctx, `PRAGMA journal_size_limit`).Scan(&n); err != nil {
				return
			}
			if n != JournalSizeLimitBytes {
				mu.Lock()
				bad = append(bad, n)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(bad) > 0 {
		t.Fatalf("journal_size_limit is %v on %d of %d borrows, want %d", bad, len(bad), samples, JournalSizeLimitBytes)
	}
}

// TestPragmasHardened checks that every connection, the reader pool's and the
// hooks database's included, runs with trusted_schema off (a schema in a
// planted database cannot run SQL functions from views or triggers) and
// cell_size_check on (a malformed page is reported, not read past).
func TestPragmasHardened(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, Options{Path: filepath.Join(dir, "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	hooks, err := OpenHooksDB(ctx, filepath.Join(dir, "hooks.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hooks.Close() }()

	for name, q := range map[string]interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}{
		"writer": db.Writer(), "reader": db.DB, "hooks": hooks.Writer(),
	} {
		var trusted, cellCheck int
		if err := q.QueryRowContext(ctx, "PRAGMA trusted_schema").Scan(&trusted); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := q.QueryRowContext(ctx, "PRAGMA cell_size_check").Scan(&cellCheck); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if trusted != 0 || cellCheck != 1 {
			t.Errorf("%s: trusted_schema=%d cell_size_check=%d, want 0 and 1", name, trusted, cellCheck)
		}
	}
}

// goodPragmas is the DSN query of a connection that passes wantFor(Options{}, wal).
func goodPragmas(wal bool) string {
	q := "_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=trusted_schema(0)&_pragma=cell_size_check(1)"
	if wal {
		q += "&_pragma=journal_mode(WAL)"
	}
	return q
}

// A connection on which a DSN pragma did not take effect is refused when it
// is created, so no query ever runs on it.
func TestConnectionWithWrongPragmaIsRefused(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, query, pragma string
		wal                 bool
	}{
		{"foreign_keys_off", "_pragma=busy_timeout(10000)&_pragma=trusted_schema(0)&_pragma=cell_size_check(1)", "foreign_keys", false},
		{"busy_timeout_wrong", "_pragma=foreign_keys(1)&_pragma=busy_timeout(5)&_pragma=trusted_schema(0)&_pragma=cell_size_check(1)", "busy_timeout", false},
		{"trusted_schema_on", "_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=cell_size_check(1)", "trusted_schema", false},
		{"not_wal", goodPragmas(false), "journal_mode", true},
		{"good", goodPragmas(true), "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, err := sqlite.NewConnector("file:" + filepath.Join(t.TempDir(), "p.db") + "?" + tc.query)
			if err != nil {
				t.Fatal(err)
			}
			db := sql.OpenDB(&checkedConnector{base: base, want: wantFor(Options{}, tc.wal)})
			defer func() { _ = db.Close() }()
			err = db.PingContext(ctx)
			if tc.pragma == "" {
				if err != nil {
					t.Fatalf("a correctly configured connection was refused: %v", err)
				}
				return
			}
			var e *ErrPragmaNotApplied
			if !errors.As(err, &e) || e.Pragma != tc.pragma {
				t.Fatalf("err = %v, want ErrPragmaNotApplied for %s", err, tc.pragma)
			}
		})
	}
}

// flipConnector hands out correctly configured connections first, then ones
// with foreign keys off.
type flipConnector struct {
	good, bad driver.Connector
	n         atomic.Int32
	goodFirst int32
}

func (f *flipConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if f.n.Add(1) <= f.goodFirst {
		return f.good.Connect(ctx)
	}
	return f.bad.Connect(ctx)
}

func (f *flipConnector) Driver() driver.Driver { return f.good.Driver() }

// A connection the pool opens after its first ones is checked too: the
// check is not a sample taken at Open.
func TestPragmaCheckedOnLaterConnections(t *testing.T) {
	ctx := context.Background()
	file := "file:" + filepath.Join(t.TempDir(), "p.db") + "?"
	good, err := sqlite.NewConnector(file + goodPragmas(false))
	if err != nil {
		t.Fatal(err)
	}
	bad, err := sqlite.NewConnector(file + "_pragma=busy_timeout(10000)&_pragma=trusted_schema(0)&_pragma=cell_size_check(1)")
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(&checkedConnector{base: &flipConnector{good: good, bad: bad, goodFirst: 2}, want: wantFor(Options{}, false)})
	defer func() { _ = db.Close() }()

	var held []*sql.Conn
	defer func() {
		for _, c := range held {
			_ = c.Close()
		}
	}()
	for i := 0; i < 2; i++ {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("connection %d: %v", i+1, err)
		}
		held = append(held, c)
	}
	_, err = db.Conn(ctx)
	var e *ErrPragmaNotApplied
	if !errors.As(err, &e) || e.Pragma != "foreign_keys" {
		t.Fatalf("third connection: err = %v, want ErrPragmaNotApplied for foreign_keys", err)
	}
}
