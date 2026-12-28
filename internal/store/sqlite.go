package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"
)

// Options configures a store. The zero value is usable for tests via
// OpenMemory; on-disk stores should set Path.
type Options struct {
	// Path is the SQLite file. Empty means a private in-memory database.
	Path string

	// ReadOnly opens without attempting migration. Used by query paths that
	// must never mutate the index.
	ReadOnly bool

	// BusyTimeout bounds how long a writer waits on a lock before failing.
	// Defaults to 10s (busyMillis). The watcher and MCP server can contend, and a hung
	// query is worse than a clear error.
	BusyTimeout time.Duration

	// SingleConn opens one connection instead of a pool, for a process that
	// writes or reads a row and exits: the pool's connections, each with its
	// own pragmas, are most of what such a process would spend.
	SingleConn bool

	// FastReadOnly skips connection-pool pragma verification and large mmap
	// setup for one-shot read-only hook/status lookups that immediately query
	// the schema themselves.
	FastReadOnly bool
	// memName names an in-memory database instead of a fresh name; the
	// migrated template uses it so new memory stores can copy it.
	memName string
	// rolledBack: a dead transaction was undone and this is the second try.
	rolledBack bool
}

// DB wraps a *sql.DB with GraphLume's connection policy applied.
//
// An on-disk writable store holds two pools on one file: the embedded reader
// pool (up to 8 connections, deferred transactions) and a writer pool of one
// connection whose transactions begin IMMEDIATE (_txlock=immediate). Every
// write transaction goes through BeginWrite. The DSN setting cannot simply be
// put on the one pool: it applies to every transaction the pool opens, read
// transactions such as graph.LoadCSR included, which would then take the
// write lock.
type DB struct {
	*sql.DB
	writer *sql.DB
	path   string
	// maxIdle is the reader pool's idle limit, restored by RecycleIdle.
	maxIdle int
	// busyMillis is the busy_timeout every pooled connection runs with, so a
	// connection that lowered it for one statement can put it back.
	busyMillis int
	// obs is the measurement connector's state; nil unless a GRAPHLUME_*
	// measurement variable is set (observe.go).
	obs *observer
	// snapSlots bounds the snapshots held at once to one fewer than the
	// reader pool's connections; nil when the pool has no connection to
	// spare, or for a writable store with no separate writer (snapshot.go).
	snapSlots chan struct{}
	// guard is the WAL guard (walguard.go); nil without a separate writer.
	guard *walGuard
	// autocheckpointOff is set while SetWriterAutocheckpoint(0) is in force:
	// a deliberately deferred checkpoint (a bulk build) which the guard
	// respects.
	autocheckpointOff atomic.Bool
	// hub is the write-pass state (writepass.go); nil without a separate
	// writer, where BeginPass is refused.
	hub *passHub
}

// Path reports the on-disk location, or "" for in-memory stores.
func (d *DB) Path() string { return d.path }

// BeginWrite opens a write transaction. On an on-disk writable store it runs
// on the one writer connection and begins IMMEDIATE: it waits for the write
// lock at BEGIN, under busy_timeout, instead of failing later with
// SQLITE_BUSY_SNAPSHOT. A writable single-connection store begins IMMEDIATE
// too. Elsewhere (in memory) it is BeginTx on the one pool there is.
//
// A goroutine that holds a write transaction must not open another: with one
// writer connection the second call waits for the first forever.
//
// Past walWriterLimitBytes of -wal it first runs the WAL guard's RESTART
// checkpoint (walguard.go), so writers cannot grow the log without bound.
//
// While a write pass is open (BeginPass), a call with the pass's context
// joins it as a savepoint; any other call waits for the pass to end, up to
// the busy timeout, and then fails with ErrPassBusy.
func (d *DB) BeginWrite(ctx context.Context) (*sql.Tx, error) {
	var tx *sql.Tx
	err := d.outsidePass(ctx, func() error {
		d.guard.beforeWrite()
		var err error
		tx, err = d.Writer().BeginTx(ctx, nil)
		return err
	})
	return tx, err
}

// writers maps the reader pool of each open store that has a separate writer
// to that writer, so that a function handed the reader pool (Migrate is called
// with db.DB) still writes on the writer connection.
var writers sync.Map // *sql.DB -> *sql.DB

// writerOf is the writer pool of the store whose reader pool is db, or db
// itself when it has none (an in-memory or single-connection store, or the
// writer pool itself).
func writerOf(db *sql.DB) *sql.DB {
	if v, ok := writers.Load(db); ok {
		if w, ok := v.(*sql.DB); ok {
			return w
		}
	}
	return db
}

// Writer is the pool write transactions use: the separate writer pool when
// there is one, otherwise the store's only pool.
func (d *DB) Writer() *sql.DB {
	if d.writer != nil {
		return d.writer
	}
	return d.DB
}

// DefaultAutocheckpointPages is SQLite's own wal_autocheckpoint default.
const DefaultAutocheckpointPages = 1000

// SetWriterAutocheckpoint sets wal_autocheckpoint on the writer connection
// (the one connection of the writer pool, which is never recycled, so the
// setting stays with it until set again). 0 turns automatic checkpoints off.
func (d *DB) SetWriterAutocheckpoint(ctx context.Context, pages int) error {
	_, err := d.ExecWrite(ctx, "PRAGMA wal_autocheckpoint = "+itoa(pages))
	if err == nil {
		d.autocheckpointOff.Store(pages == 0)
	}
	return err
}

// SeparateWriter reports whether writes have their own connection.
func (d *DB) SeparateWriter() bool { return d.writer != nil }

// RecycleIdle closes the reader pool's idle connections. SQLite reads
// sqlite_stat1 when a connection opens or runs ANALYZE itself, so after an
// ANALYZE on one connection the others keep planning with the old
// statistics until they are replaced; a closed idle connection reopens with
// the new ones. Busy connections are replaced by the connection lifetime.
func (d *DB) RecycleIdle() {
	n := d.maxIdle
	if n <= 0 {
		return
	}
	d.SetMaxIdleConns(0)
	d.SetMaxIdleConns(n)
}

// Close closes both pools and, when measurement is on, its output.
//
// The WAL guard is stopped first: it checkpoints on the writer connection,
// and a checkpoint it began must finish before that connection is closed.
func (d *DB) Close() error {
	d.guard.stop()
	var werr error
	if d.writer != nil {
		writers.Delete(d.DB)
		werr = d.writer.Close()
	}
	err := errors.Join(d.DB.Close(), werr)
	if d.obs != nil {
		if cerr := d.obs.close(); err == nil {
			err = cerr
		}
	}
	return err
}

// ErrEmptyFile is the cause of ErrCorrupt for a file with nothing in it.
var ErrEmptyFile = errors.New("the file is empty")

// Open opens (creating if needed) a store and applies connection pragmas.
//
// It does not migrate; call Migrate explicitly so callers decide when schema
// changes happen. `graphlume init` migrates, query paths do not.
func Open(ctx context.Context, opts Options) (*DB, error) {
	db, err := open(ctx, opts)
	if err != nil {
		return nil, explainAccess(opts.Path, !opts.ReadOnly && !opts.FastReadOnly, err)
	}
	return db, nil
}

func open(ctx context.Context, opts Options) (*DB, error) {
	if opts.FastReadOnly {
		opts.ReadOnly = true
		opts.SingleConn = true
	}
	dsn, path := buildDSN(opts)

	if path != "" {
		if err := refuseLinks(path); err != nil {
			return nil, err
		}
		if err := refuseForeignJournal(path); err != nil {
			return nil, err
		}
	}

	if path != "" {
		// A zero-byte file is a valid empty database to SQLite, so it would
		// read as "schema v0, run index to upgrade". An index file is never
		// legitimately empty (the schema is written when it is created), so
		// it is a truncated or interrupted one and is reported as corrupt.
		if fi, err := os.Stat(path); err == nil && fi.Size() == 0 {
			return nil, &ErrCorrupt{Path: path, Cause: ErrEmptyFile}
		}
	}

	if path != "" && opts.ReadOnly {
		// A read-only open never creates anything, the index directory
		// included: a query against a missing index reports it missing.
		if _, err := os.Stat(path); err != nil {
			return nil, fmt.Errorf("open index: %w", err)
		}
	}

	if path != "" && !opts.ReadOnly {
		// SQLite opens a file it may not write for reading instead, and the
		// first write then fails with "attempt to write a readonly database".
		if err := access(path, accessWrite); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("open index: %w", err)
		}
		// 0o750: the index is a structural map of private source code and has
		// no reason to be world-readable.
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, fmt.Errorf("create index directory: %w", err)
		}
	}

	if path != "" && !opts.ReadOnly && !opts.SingleConn {
		// Open the 1-connection writer first so database-level persistent
		// pragmas (auto_vacuum, journal_mode=WAL) are applied once on it;
		// the reader pool connections omit those pragmas so opening new
		// reader connections while the writer holds BEGIN IMMEDIATE never
		// contends on the write lock.
		// The writer pool goes through openSQL as the reader pool does: every
		// write transaction runs on it, so the measurement connector (crash
		// points, transaction statistics) has to see it.
		hub := &passHub{}
		w, obs, err := openSQL(writerDSN(dsn)+"&_txlock=immediate", path, nil, wantFor(opts, true).withDatabase(), hub.connector(true))
		if err != nil {
			return nil, fmt.Errorf("open sqlite writer: %w", err)
		}
		w.SetMaxOpenConns(1)
		w.SetMaxIdleConns(1)
		w.SetConnMaxLifetime(0)
		// Creates the writer's one connection, which checks its pragmas
		// (WAL included) as it is created.
		if err := firstConn(ctx, w, path); err != nil {
			_ = w.Close()
			return nil, err
		}
		readerDSN, _ := buildReaderPoolDSN(opts)
		db, _, err := openSQL(readerDSN, path, obs, wantFor(opts, false), hub.connector(false))
		if err != nil {
			_ = w.Close()
			return nil, fmt.Errorf("open sqlite: %w", err)
		}
		maxConns := maxOpenConns(opts)
		db.SetMaxOpenConns(maxConns)
		db.SetMaxIdleConns(maxConns)
		// A reader connection is replaced after 15 minutes so that it picks
		// up statistics written by a later ANALYZE (see RecycleIdle). The
		// writer pool keeps its one connection for good.
		db.SetConnMaxLifetime(15 * time.Minute)
		if !opts.FastReadOnly {
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
				_ = db.Close()
				_ = w.Close()
				if IsCorrupt(err) {
					return nil, &ErrCorrupt{Path: path, Cause: err}
				}
				return nil, err
			}
		}
		makePrivate(path)
		d := &DB{DB: db, writer: w, path: path, maxIdle: maxConns, busyMillis: busyMillis(opts), obs: obs, hub: hub}
		if maxConns > 1 {
			d.snapSlots = make(chan struct{}, maxConns-1)
		}
		startWALGuard(d)
		writers.Store(db, w)
		return d, nil
	}

	if path != "" && !opts.ReadOnly {
		// A writable single-connection store (hooks.db): its one connection
		// is its writer, so its transactions begin IMMEDIATE as the writer
		// pool's do.
		dsn += "&_txlock=immediate"
	}
	want := wantFor(opts, path != "" && !opts.ReadOnly)
	if want.wal {
		want = want.withDatabase()
	}
	db, obs, err := openSQL(dsn, path, nil, want, nil)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// modernc's driver serialises access per connection. Indexing is a single
	// writer with many concurrent readers, which WAL handles well.
	maxConns := maxOpenConns(opts)
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	db.SetConnMaxLifetime(0)

	if !opts.FastReadOnly {
		if path != "" {
			// Reads the first page and the schema, which is where a truncated or
			// overwritten file is first noticed. Without it the pragma check below
			// swallows the driver's error and the first query reports a bare
			// "database disk image is malformed (11)".
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
				_ = db.Close()
				if opts.ReadOnly && needsRollback(err) && !opts.rolledBack {
					if rerr := rollBackDeadTransaction(ctx, path); rerr == nil {
						opts.rolledBack = true
						return open(ctx, opts)
					}
				}
				if IsCorrupt(err) {
					return nil, &ErrCorrupt{Path: path, Cause: err}
				}
				return nil, err
			}
		}

		if path == "" {
			// An in-memory store: create its connection so a pragma that did
			// not take effect is reported by Open.
			if err := firstConn(ctx, db, path); err != nil {
				_ = db.Close()
				return nil, err
			}
		}
	}
	if path != "" && !opts.ReadOnly {
		makePrivate(path)
	}
	d := &DB{DB: db, path: path, maxIdle: maxConns, busyMillis: busyMillis(opts), obs: obs}
	// A read-only store of a file is how `graphlume serve` reads the index,
	// with the writer in another handle or another process. Its calls hold a
	// snapshot as a store with its own writer does: one state per answer,
	// and one read transaction per call instead of one per statement (the
	// WAL lock calls of those were 11% of the server's CPU in a query loop).
	if path != "" && opts.ReadOnly && maxConns > 1 {
		d.snapSlots = make(chan struct{}, maxConns-1)
	}
	return d, nil
}

func maxOpenConns(opts Options) int {
	if opts.SingleConn {
		return 1
	}
	if opts.Path == "" {
		// A shared in-memory DB must use one connection: each new connection
		// to ":memory:" would otherwise get its own empty database.
		return 1
	}
	// Capped by the CPUs the process may use: more readers than that only
	// add page caches without adding parallelism.
	return max(1, min(8, runtime.GOMAXPROCS(0)))
}

// readerCachePragma is the page cache of a reader-pool connection (8 MB).
const readerCachePragma = "cache_size(-8000)"

// The separate writer connection of a writable store (an index run, a watch
// session) has a 16 MB page cache and no memory map.
//
// SQLite's heap is outside the Go heap, and so outside the soft memory limit,
// and it is costlier than the pragma says: a page-cache slot is a page plus
// SQLite's header, which the allocator rounds up to the next size class, so
// the 64 MB cache the writer had cost about 125 MB of process memory. With
// the 256 MiB map on as well, every page the writer read stayed resident a
// second time as a mapped file page.
//
// MEASURED, a cold index of prometheus (1,336 files, 17 MiB of source, 76 MB
// index) on a 14-core Apple machine, SQLite's heap at its peak and the process
// footprint: 64 MB cache with the map 173 MB and 704 MB; 16 MB with no map
// 69 MB and 604 MB, at the same CPU time and with the same rows. Readers keep
// the map: a reader's pages come from it without a copy, and turning it off
// for them too made their caches fill instead (126 MB of SQLite heap). The
// writer's misses are read from the OS file cache, which holds a file this
// size whole.
const (
	writerCachePragma = "cache_size(-16000)"
	writerMmapPragma  = "mmap_size(0)"
)

// The page cache and memory map of every other connection to a file.
const (
	fileCachePragma = "cache_size(-64000)"
	fileMmapPragma  = "mmap_size(268435456)"
)

// SQLiteReserveBytes is the memory an index run's SQLite holds outside the Go
// heap at its peak, which a whole-process memory limit leaves out of the Go
// heap's share: the writer's cache and the readers',
// statements, schema copies and FTS5's merge buffers. Measured: 69 MB at the
// peak of a cold index of prometheus.
const SQLiteReserveBytes int64 = 96 << 20

// memCounter names in-memory databases uniquely.
//
// This is not cosmetic. `file::memory:?cache=shared` is a SINGLE database
// shared by every connection in the process, so two Open calls would silently
// hand back the same store: one test's writes would appear in another's reads.
// Naming each one (`file:graphlume-mem-N?mode=memory&cache=shared`) gives real
// isolation while still allowing several connections to reach the same
// database when needed.
var memCounter atomic.Uint64

// connectionPragmas are applied in the DSN so they take effect on EVERY
// connection the pool opens.
//
// This is not a style preference; it is a correctness requirement whose violation causes
// a real data-integrity bug.
//
// SQLite pragmas are PER-CONNECTION. Issuing
// `db.ExecContext(ctx, "PRAGMA foreign_keys = ON") borrows one
// connection from the pool, configures it, and returns it. The other seven run
// with foreign keys OFF, so ON DELETE CASCADE silently does not fire — and the
// verification query that follows may reuse the connection just
// configured, so the check cannot detect it.
//
// A 30-second soak with concurrent readers produced 1,010 dangling symbols
// (a symbol whose file row is gone — exactly the failure spec §44 requires us
// to prevent) and 505 orphaned FTS rows that later abort indexing with a UNIQUE
// constraint violation once FTS5 recycles a rowid. Sampling 64 connections
// showed 62 with foreign keys off.
//
// Anything that must hold for all queries belongs here, never in an Exec.
func connectionPragmas(opts Options) []string {
	if opts.FastReadOnly {
		return []string{
			"busy_timeout(" + itoa(busyMillis(opts)) + ")",
			"trusted_schema(0)",
			"cell_size_check(1)",
			"temp_store(MEMORY)",
			"cache_size(-8000)",
		}
	}
	return []string{
		// Referential integrity. The graph invariant gate depends on it.
		"foreign_keys(1)",
		"busy_timeout(" + itoa(busyMillis(opts)) + ")",
		// A database file is input: a repository can commit one, and a
		// snapshot comes from elsewhere. With trusted_schema off, SQL
		// functions with side effects cannot run from its views, triggers
		// or CHECK constraints; with cell_size_check on, a malformed b-tree
		// page is reported as corruption instead of being read past.
		"trusted_schema(0)",
		"cell_size_check(1)",
		"synchronous(NORMAL)",
		"temp_store(MEMORY)",
		fileCachePragma,
		fileMmapPragma,
		"analysis_limit(400)",
	}
}

// uriPath escapes the characters that end or alter the path part of a SQLite
// URI: '%' (escape), '?' (starts the query) and '#' (starts the fragment). An
// unescaped '#' truncated the path, so every index under a directory with a
// '#' in its name opened the same database file.
func uriPath(p string) string {
	return strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(p)
}

func buildDSN(opts Options) (dsn, path string) {
	params := make([]string, 0, 8)
	for _, p := range connectionPragmas(opts) {
		params = append(params, "_pragma="+p)
	}

	if opts.Path == "" {
		name := opts.memName
		if name == "" {
			name = fmt.Sprintf("graphlume-mem-%d", memCounter.Add(1))
		}
		return "file:" + name + "?mode=memory&cache=shared&" + strings.Join(params, "&"), ""
	}

	path = opts.Path
	if !opts.ReadOnly {
		// The two database-level settings, auto_vacuum (newDatabasePragma)
		// and journal_mode=WAL, are not here: the driver runs DSN pragmas
		// without the caller's context, and they are applied, under it and
		// only when the file does not have them yet, as each connection is
		// created (applyDatabasePragmas).
		params = append(params, "_pragma=journal_size_limit("+itoa(JournalSizeLimitBytes)+")")
	} else {
		params = append(params, "mode=ro")
		// A WAL database is read through a shared-memory file (-shm) that a
		// reader must be able to create. In a directory the user cannot write
		// to (a read-only checkout, a mounted snapshot, chmod 555) that fails
		// with "attempt to write a readonly database" even for a plain SELECT.
		// immutable=1 tells SQLite the file cannot change, so it reads the
		// main file without -shm or -wal. It is used only when nothing could
		// be writing (the directory is not writable) and no -wal holds
		// pages the main file lacks, which immutable would ignore.
		if readOnlyLocation(path) {
			params = append(params, "immutable=1")
		}
	}
	return "file:" + uriPath(path) + "?" + strings.Join(params, "&"), path
}

// buildReaderPoolDSN builds the DSN for the multi-connection reader pool when
// a separate writer connection handles database-level pragmas (auto_vacuum,
// journal_mode=WAL). Omitting those two pragmas prevents newly opened reader
// connections from contending on the write lock while the writer holds BEGIN IMMEDIATE.
func buildReaderPoolDSN(opts Options) (dsn, path string) {
	params := make([]string, 0, 8)
	for _, p := range connectionPragmas(opts) {
		if strings.HasPrefix(p, "cache_size(") {
			p = readerCachePragma
		}
		params = append(params, "_pragma="+p)
	}
	params = append(params, "_pragma=journal_size_limit("+itoa(JournalSizeLimitBytes)+")")
	return "file:" + uriPath(opts.Path) + "?" + strings.Join(params, "&"), opts.Path
}

// writerDSN is dsn, the DSN buildDSN made for a writable store's file, with
// the writer connection's page cache and memory map (writerCachePragma,
// writerMmapPragma) in place of the readers'.
func writerDSN(dsn string) string {
	return strings.NewReplacer(
		"_pragma="+fileCachePragma, "_pragma="+writerCachePragma,
		"_pragma="+fileMmapPragma, "_pragma="+writerMmapPragma,
	).Replace(dsn)
}

func busyMillis(opts Options) int {
	d := opts.BusyTimeout
	if d <= 0 {
		d = 10 * time.Second
	}
	return int(d / time.Millisecond)
}

func itoa(i int) string { return fmt.Sprintf("%d", i) }

// firstConn creates a pool's first connection, which checkedConnector checks
// as it is created, and reports a damaged file as ErrCorrupt.
//
// Pragmas are not sampled across the pool here: every connection is checked
// when the driver creates it (connpragmas.go), the ones opened later
// included, so filling the pool at Open to sample it would only make every
// command load the schema on each of its connections.
func firstConn(ctx context.Context, db *sql.DB, path string) error {
	err := db.PingContext(ctx)
	if err == nil {
		return nil
	}
	if path != "" && IsCorrupt(err) {
		return &ErrCorrupt{Path: path, Cause: err}
	}
	return err
}

// OpenMemory is a convenience for tests: an in-memory store, fully migrated.
func OpenMemory(ctx context.Context) (*DB, error) {
	db, err := Open(ctx, Options{})
	if err != nil {
		return nil, err
	}
	// A copy of a store migrated once in this process, then Migrate, which
	// finds every migration applied. Running the migrations themselves costs
	// a test about 80 ms, and seconds under the race detector.
	if err := restoreMemoryTemplate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// memTemplate is an in-memory store migrated once per process and kept open,
// so its shared-cache database lives as long as the process and new memory
// stores can copy it.
var memTemplate struct {
	once sync.Once
	uri  string
	db   *DB
	err  error
}

// memTemplateName names the template's in-memory database.
const memTemplateName = "graphlume-mem-template"

// restorer is the driver connection's restore from another database.
type restorer interface {
	NewRestore(srcURI string) (*sqlite.Backup, error)
}

// restoreMemoryTemplate copies the migrated template into db, a new memory
// store. Where the driver connection cannot restore, or the migrations are a
// test's own, db is left as it is and Migrate builds it the slow way.
func restoreMemoryTemplate(ctx context.Context, db *DB) error {
	// The template holds the embedded migrations; a test that swapped them
	// (WithMigrationsForTesting) gets its own, applied by Migrate.
	if migrationOverride.Load() != nil {
		return nil
	}
	memTemplate.once.Do(func() {
		t, err := Open(ctx, Options{memName: memTemplateName})
		if err == nil {
			_, err = Migrate(ctx, t.DB, func() int64 { return 0 })
		}
		if err != nil {
			if t != nil {
				_ = t.Close()
			}
			memTemplate.err = err
			return
		}
		memTemplate.db = t
		memTemplate.uri = "file:" + memTemplateName + "?mode=memory&cache=shared"
	})
	if memTemplate.err != nil || memTemplate.uri == "" {
		return nil
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("open memory store: %w", err)
	}
	defer func() { _ = conn.Close() }()
	return conn.Raw(func(dc any) error {
		r, ok := dc.(restorer)
		if !ok {
			return nil
		}
		b, err := r.NewRestore(memTemplate.uri)
		if err != nil {
			return fmt.Errorf("copy the migrated template: %w", err)
		}
		if _, err := b.Step(-1); err != nil {
			_ = b.Finish()
			return fmt.Errorf("copy the migrated template: %w", err)
		}
		return b.Finish()
	})
}

// VerifyFTS5 confirms the FTS5 module is present in this build.
//
// modernc.org/sqlite enables FTS5 via a codegen flag but does not document it.
// Undocumented means unpromised, so GraphLume checks at startup rather than
// discovering it as a mangled search result later.
func VerifyFTS5(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "PRAGMA compile_options")
	if err != nil {
		return fmt.Errorf("read compile_options: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var opt string
		if err := rows.Scan(&opt); err != nil {
			return err
		}
		if opt == "ENABLE_FTS5" {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return fmt.Errorf("SQLite build lacks FTS5 (ENABLE_FTS5 absent); " +
		"search is unavailable — this indicates an unexpected modernc.org/sqlite build")
}

// readOnlyLocation reports whether a reader of the database at path cannot
// create the -shm file next to it, and no -wal holds data the main file lacks.
// It writes nothing: it asks the OS whether the volume is read-only or the
// directory unwritable.
func readOnlyLocation(path string) bool {
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > 0 {
		return false
	}
	return dirReadOnly(filepath.Dir(path))
}

// newDatabasePragma makes a database this build creates reclaim free pages
// incrementally (see Compact). SQLite records the mode when the file is first
// written, so the setting has effect only on a new, empty database and is a
// no-op on one that already holds tables: an index created with another mode
// keeps it (until a VACUUM on the connection rebuilds the file in this one),
// and Compact leaves such an index alone.
const newDatabasePragma = "auto_vacuum = INCREMENTAL"

// JournalSizeLimitBytes is PRAGMA journal_size_limit on every writable
// connection: 64 MiB.
//
// It does not cap how large the WAL grows; that is bounded by the largest
// write transaction and by readers that keep a checkpoint from resetting the
// log. It truncates the -wal file to this size (or to the size of the commit
// that follows a reset, if larger) at the first commit after a checkpoint has
// reset the log, so a WAL that grew during a full index does not stay
// hundreds of MB on disk.
const JournalSizeLimitBytes = 64 << 20

// ErrLinkedIndexPath is a database path, its directory, or a file SQLite
// keeps beside it (-wal, -shm), that is a symbolic link.
type ErrLinkedIndexPath struct{ Path string }

func (e *ErrLinkedIndexPath) Error() string {
	return fmt.Sprintf("%s is a symbolic link or not a plain directory; GraphLume opens an index only through a real "+
		"directory and real files, so a link committed to a repository cannot place the index, or read one, outside it. "+
		"Nothing was opened or written: remove the link and run the command again", e.Path)
}

// refuseLinks refuses path when its directory, the file itself or its -wal,
// -shm or -journal is a symbolic link. SQLite follows a link at every one of them, and a
// repository can commit .graphlume, or a file in it, as a link to anywhere
// the user can write. Only the last two levels are checked: the directories
// above the index's are the user's own path to the repository, which may
// legitimately pass through links (/tmp on macOS is one).
func refuseLinks(path string) error {
	dir := filepath.Dir(path)
	if fi, err := os.Lstat(dir); err == nil && (fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir()) {
		return &ErrLinkedIndexPath{Path: dir}
	}
	for _, p := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return &ErrLinkedIndexPath{Path: p}
		}
	}
	return nil
}

// makePrivate removes group and other access from the database and the
// -wal and -shm SQLite created beside it. SQLite creates the database with
// the process's umask (usually 0644), and the -wal and -shm with the
// database's own mode, so tightening the database once tightens every later
// -wal and -shm too. Best effort: a file this user does not own is left as
// it is.
func makePrivate(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 != 0 {
			_ = os.Chmod(p, fi.Mode().Perm()&^0o077)
		}
	}
}
