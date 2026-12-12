package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

// Measurement variables. Each turns on part of the measurement connector;
// with none set, Open uses the driver directly and nothing here runs.
const (
	// EnvTxStats names a file: one JSON line per write transaction.
	EnvTxStats = "GRAPHLUME_TXSTATS"
	// EnvCrashpoint lists or triggers crash points; see crashpoint.go.
	EnvCrashpoint = "GRAPHLUME_CRASHPOINT"
	// EnvReaderWatchdog is a duration: log any read open longer; see watchdog.go.
	EnvReaderWatchdog = "GRAPHLUME_READER_WATCHDOG"
	// EnvSQLCapture names a directory to record the statements run in; see sqlcapture.go.
	EnvSQLCapture = "GRAPHLUME_SQL_CAPTURE"
)

type observeConfig struct {
	txStats    string
	crash      *crashSpec
	watchdog   time.Duration
	sqlCapture string
}

func (c observeConfig) enabled() bool {
	return c.txStats != "" || c.crash != nil || c.watchdog > 0 || c.sqlCapture != ""
}

var (
	observeOnce sync.Once
	observeCfg  observeConfig
)

func loadObserveConfig() observeConfig {
	observeOnce.Do(func() { observeCfg = observeConfigFromEnv(os.Getenv) })
	return observeCfg
}

func observeConfigFromEnv(get func(string) string) observeConfig {
	c := observeConfig{txStats: get(EnvTxStats)}
	if s := get(EnvCrashpoint); s != "" {
		spec, err := parseCrashSpec(s)
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "graphlume:", err)
		} else {
			c.crash = spec
		}
	}
	switch v := get(EnvReaderWatchdog); v {
	case "":
	case "1":
		c.watchdog = DefaultReaderWatchdog
	default:
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.watchdog = d
		} else {
			_, _ = fmt.Fprintf(os.Stderr, "graphlume: %s=%q is not a duration; the watchdog is off\n", EnvReaderWatchdog, v)
		}
	}
	c.sqlCapture = get(EnvSQLCapture)
	return c
}

// openSQL opens the pool: the driver itself, or the measurement connector
// around it when a measurement variable is set. obs, when not nil, is the
// observer of another pool on the same file (the writer pool and the reader
// pool share one, so crash points count both pools' boundaries together);
// nil makes a new one.
//
// want is checked on every connection as the driver creates it, inside
// every other connector (connpragmas.go), so its reads are not measured.
//
// wrap, when not nil, wraps the connector last (outside the measurement
// connector): the write-pass connector (writepass.go).
func openSQL(dsn, path string, obs *observer, want pragmaWant, wrap func(driver.Connector) driver.Connector) (*sql.DB, *observer, error) {
	cfg := loadObserveConfig()
	base, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, nil, err
	}
	base = &checkedConnector{base: base, want: want}
	if cfg.enabled() {
		if obs == nil {
			obs = newObserver(cfg, path)
		}
		base = &observedConnector{base: base, obs: obs}
	}
	if wrap != nil {
		base = wrap(base)
	}
	return sql.OpenDB(base), obs, nil
}

// observer is the per-DB measurement state.
type observer struct {
	cfg     observeConfig
	path    string
	readers *readerTable
	capture *sqlCapture

	mu        sync.Mutex
	txOut     *os.File
	crashList *os.File
}

func newObserver(cfg observeConfig, path string) *observer {
	o := &observer{cfg: cfg, path: path}
	if cfg.watchdog > 0 {
		o.readers = newReaderTable(cfg.watchdog, path)
	}
	if cfg.sqlCapture != "" {
		o.capture = &sqlCapture{dir: cfg.sqlCapture}
	}
	return o
}

func (o *observer) close() error {
	if o.readers != nil {
		o.readers.stop()
	}
	if o.capture != nil {
		o.capture.close()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.crashList != nil {
		_ = o.crashList.Close()
		o.crashList = nil
	}
	if o.txOut != nil {
		err := o.txOut.Close()
		o.txOut = nil
		return err
	}
	return nil
}

// txRecord is one write transaction (kind "tx") or one autocommit write
// statement (kind "stmt").
type txRecord struct {
	Site     string  `json:"site"`
	Kind     string  `json:"kind"`
	MS       float64 `json:"ms"`
	WALBytes int64   `json:"wal_bytes"`
	PID      int     `json:"pid"`
	OK       bool    `json:"ok"`
}

func (o *observer) walBytes() int64 {
	if o.path == "" {
		return 0
	}
	fi, err := os.Stat(o.path + "-wal")
	if err != nil {
		return 0
	}
	return fi.Size()
}

func (o *observer) record(site, kind string, began time.Time, err error) {
	if o.cfg.txStats == "" {
		return
	}
	rec := txRecord{Site: site, Kind: kind, MS: float64(time.Since(began).Microseconds()) / 1000,
		WALBytes: o.walBytes(), PID: os.Getpid(), OK: err == nil}
	b, jerr := json.Marshal(rec)
	if jerr != nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.txOut == nil {
		f, ferr := os.OpenFile(o.cfg.txStats, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path the developer names
		if ferr != nil {
			return
		}
		o.txOut = f
	}
	_, _ = o.txOut.Write(append(b, '\n'))
}

const storePkg = "github.com/satyendrakumarsingh/graphlume/internal/store."

// callerSite names the first function outside database/sql, the driver, the
// runtime, this connector and the write-pass one (and DB.BeginWrite, which only picks the pool):
// the code that asked for the statement or transaction. "registry.(*Writer).Close", not a full import path.
func callerSite() string {
	site, _ := callerFrame()
	return site
}

// callerFrame is callerSite and the source file of that function.
func callerFrame() (site, file string) {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		fn := f.Function
		skip := strings.HasPrefix(fn, "database/sql.") || strings.HasPrefix(fn, "modernc.org/") ||
			strings.HasPrefix(fn, "runtime.") ||
			strings.HasPrefix(fn, storePkg+"(*observed") || strings.HasPrefix(fn, storePkg+"(*observer)") ||
			strings.HasPrefix(fn, storePkg+"(*pass") || strings.HasPrefix(fn, storePkg+"(*savepointTx)") ||
			strings.HasPrefix(fn, storePkg+"callerSite") || writeEntry(fn) ||
			fn == storePkg+"(*DB).QueryContext" || fn == storePkg+"(*DB).QueryRowContext"
		if !skip && fn != "" {
			return shortFunc(fn), f.File
		}
		if !more {
			return "unknown", ""
		}
	}
}

// writeEntry reports whether fn is one of the store's own write entry points
// (or a closure of one), which callerFrame looks past to their caller.
func writeEntry(fn string) bool {
	for _, m := range []string{"BeginWrite", "ExecWrite", "ScanWrite", "outsidePass"} {
		if fn == storePkg+"(*DB)."+m || strings.HasPrefix(fn, storePkg+"(*DB)."+m+".") {
			return true
		}
	}
	return false
}

func shortFunc(fn string) string {
	if i := strings.LastIndex(fn, "/"); i >= 0 {
		return fn[i+1:]
	}
	return fn
}

// isWriteSQL reports whether a statement writes to the database.
func isWriteSQL(q string) bool {
	s := strings.TrimSpace(q)
	for strings.HasPrefix(s, "--") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = strings.TrimSpace(s[i+1:])
		} else {
			return false
		}
	}
	u := strings.ToUpper(s)
	for _, kw := range []string{"INSERT", "UPDATE", "DELETE", "REPLACE", "CREATE", "DROP", "ALTER", "VACUUM", "REINDEX", "ANALYZE"} {
		if strings.HasPrefix(u, kw) {
			return true
		}
	}
	// The one pragma Compact writes with: each statement moves pages and
	// commits on its own.
	if p, ok := strings.CutPrefix(u, "PRAGMA"); ok && strings.HasPrefix(strings.TrimSpace(p), "INCREMENTAL_VACUUM") {
		return true
	}
	if strings.HasPrefix(u, "WITH") {
		for _, kw := range []string{" INSERT ", " UPDATE ", " DELETE ", " REPLACE ", "\nINSERT ", "\nUPDATE ", "\nDELETE "} {
			if strings.Contains(u, kw) {
				return true
			}
		}
	}
	return false
}

type observedConnector struct {
	base driver.Connector
	obs  *observer
}

func (c *observedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &observedConn{conn: conn, obs: c.obs}, nil
}

func (c *observedConnector) Driver() driver.Driver { return c.base.Driver() }

// observedConn forwards every method database/sql uses to modernc's conn.
type observedConn struct {
	conn driver.Conn
	obs  *observer
	tx   *observedTx // the open transaction on this connection, if any
}

var errNotSupported = errors.New("store: the sqlite driver does not support this")

func (c *observedConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *observedConn) captureSQL(query string) {
	if c.obs.capture != nil {
		site, file := callerFrame()
		c.obs.capture.note(site, strings.HasSuffix(file, "_test.go"), query)
	}
}

func (c *observedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	c.captureSQL(query)
	p, ok := c.conn.(driver.ConnPrepareContext)
	if !ok {
		return nil, errNotSupported
	}
	s, err := p.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &observedStmt{stmt: s, conn: c, query: query}, nil
}

func (c *observedConn) Close() error { return c.conn.Close() }

// Unwrap is the driver's own connection, which sqlite.Limit reaches through
// this wrapper to set a per-connection limit (LimitConn).
func (c *observedConn) Unwrap() driver.Conn { return c.conn }

func (c *observedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *observedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	b, ok := c.conn.(driver.ConnBeginTx)
	if !ok {
		return nil, errNotSupported
	}
	site := callerSite()
	t, err := b.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	ot := &observedTx{tx: t, conn: c, site: site, began: time.Now(), readOnly: opts.ReadOnly}
	if c.obs.readers != nil {
		ot.reader = c.obs.readers.begin(site)
	}
	c.tx = ot
	return ot, nil
}

// exec runs one statement, accounting for it as part of the open
// transaction or, outside one, as its own write.
func (c *observedConn) exec(query string, run func() error) error {
	write := isWriteSQL(query)
	if c.tx != nil {
		if write {
			c.tx.wrote = true
		}
		return run()
	}
	if !write {
		return run()
	}
	site := callerSite()
	began := time.Now()
	c.obs.boundary(site, "pre-stmt")
	err := run()
	c.obs.record(site, "stmt", began, err)
	if err == nil {
		c.obs.boundary(site, "post-stmt")
	}
	return err
}

func (c *observedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.captureSQL(query)
	e, ok := c.conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	var res driver.Result
	err := c.exec(query, func() error {
		var err error
		res, err = e.ExecContext(ctx, query, args)
		return err
	})
	return res, err
}

func (c *observedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.captureSQL(query)
	q, ok := c.conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	if c.tx != nil && isWriteSQL(query) { // INSERT ... RETURNING
		c.tx.wrote = true
	}
	rows, err := q.QueryContext(ctx, query, args)
	return c.track(rows, err)
}

// track registers rows read outside a transaction with the watchdog; a
// transaction's reads are covered by the transaction's own entry.
func (c *observedConn) track(rows driver.Rows, err error) (driver.Rows, error) {
	if err != nil || c.obs.readers == nil || c.tx != nil {
		return rows, err
	}
	id := c.obs.readers.begin(callerSite())
	return &observedRows{Rows: rows, end: func() { c.obs.readers.end(id) }}, nil
}

func (c *observedConn) Ping(ctx context.Context) error {
	if p, ok := c.conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *observedConn) ResetSession(ctx context.Context) error {
	if r, ok := c.conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *observedConn) IsValid() bool {
	if v, ok := c.conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

type observedTx struct {
	tx       driver.Tx
	conn     *observedConn
	site     string
	began    time.Time
	readOnly bool
	wrote    bool
	reader   int64
}

func (t *observedTx) Commit() error {
	t.conn.tx = nil
	if t.reader != 0 {
		defer t.conn.obs.readers.end(t.reader)
	}
	write := t.wrote && !t.readOnly
	if write {
		t.conn.obs.boundary(t.site, "pre-commit")
	}
	err := t.tx.Commit()
	if write {
		t.conn.obs.record(t.site, "tx", t.began, err)
		if err == nil {
			t.conn.obs.boundary(t.site, "post-commit")
		}
	}
	return err
}

func (t *observedTx) Rollback() error {
	t.conn.tx = nil
	if t.reader != 0 {
		defer t.conn.obs.readers.end(t.reader)
	}
	err := t.tx.Rollback()
	if t.wrote && !t.readOnly {
		t.conn.obs.record(t.site, "tx", t.began, errors.New("rolled back"))
	}
	return err
}

type observedStmt struct {
	stmt  driver.Stmt
	conn  *observedConn
	query string
}

func (s *observedStmt) Close() error  { return s.stmt.Close() }
func (s *observedStmt) NumInput() int { return s.stmt.NumInput() }

func (s *observedStmt) Exec(args []driver.Value) (driver.Result, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.ExecContext(context.Background(), named)
}

func (s *observedStmt) Query(args []driver.Value) (driver.Rows, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.QueryContext(context.Background(), named)
}

func (s *observedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	e, ok := s.stmt.(driver.StmtExecContext)
	if !ok {
		return nil, errNotSupported
	}
	var res driver.Result
	err := s.conn.exec(s.query, func() error {
		var err error
		res, err = e.ExecContext(ctx, args)
		return err
	})
	return res, err
}

func (s *observedStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	q, ok := s.stmt.(driver.StmtQueryContext)
	if !ok {
		return nil, errNotSupported
	}
	if s.conn.tx != nil && isWriteSQL(s.query) {
		s.conn.tx.wrote = true
	}
	rows, err := q.QueryContext(ctx, args)
	return s.conn.track(rows, err)
}
