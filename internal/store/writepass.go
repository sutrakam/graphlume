package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A write pass is one write transaction that a run of ordinary writes joins:
// an incremental pass small enough to publish whole (pipeline.AtomicPass).
//
// BeginPass runs BEGIN IMMEDIATE on the writer connection and returns a
// context that carries the pass. With that context:
//
//   - BeginWrite returns a savepoint inside the pass instead of a new
//     transaction, so a function that commits its own work commits it to
//     the pass, and a function that fails rolls back only its own part;
//   - a read on the reader pool runs on the writer connection, so the pass
//     reads what it has written and not the snapshot from before it.
//
// Readers in other processes, and in this one without the pass's context,
// keep the snapshot from before the pass until it commits (WAL): they see
// the index before the pass or after it, never part way.
//
// Lock order: the caller takes the index lock (reindex.lock) before
// BeginPass, which takes the write lock, never the other way round. Another
// writer of this process waits for the pass to end, up to the busy timeout
// (BeginWrite); one in another process waits in BEGIN IMMEDIATE under its own
// busy timeout. Nothing waits unbounded.
//
// A pass is not available on a store without a separate writer connection
// (in memory, single-connection): BeginPass returns ErrNoWritePass.

// ErrNoWritePass is BeginPass on a store that has no separate writer.
var ErrNoWritePass = errors.New("store: this store has no separate writer connection for a write pass")

// ErrPassBusy is a write that waited for another write pass of this process
// to end for longer than the busy timeout.
var ErrPassBusy = errors.New("store: an index write pass held the writer past the busy timeout")

// errPassHeld is the writer connection refusing a transaction while a pass
// it does not belong to is open; BeginWrite waits for the pass and retries.
var errPassHeld = errors.New("store: the writer connection is in another write pass")

// errPassLost is a pass whose connection was closed (and so rolled back)
// under it.
var errPassLost = errors.New("store: the write pass lost its connection; nothing it wrote was kept")

// passSavepoint names the savepoint a write inside a pass runs in.
const passSavepoint = "graphlume_pass_step" //nolint:gosec // G101: a savepoint name, not a credential

type passKey struct{}

// passOf is the write pass ctx carries, or nil.
func passOf(ctx context.Context) *WritePass {
	p, _ := ctx.Value(passKey{}).(*WritePass)
	return p
}

// InPass reports whether ctx carries a write pass, whose reads see what it
// has written and not yet committed.
func InPass(ctx context.Context) bool { return passOf(ctx) != nil }

// WritePass is an open write pass; see BeginPass.
type WritePass struct {
	d    *DB
	wc   *passConn // the writer connection the pass began on
	live atomic.Bool
	done chan struct{}
	once sync.Once
}

// passHub is a store's write-pass state, shared by its two pools.
type passHub struct {
	mu  sync.Mutex
	cur *WritePass
	// closedChanges is the rows changed on writer connections that have
	// since been closed (WriteCount); a connection that could not say adds
	// one, so the count still moves.
	closedChanges atomic.Int64
}

// current is the open pass, or nil.
func (h *passHub) current() *WritePass {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cur
}

// wait returns once no pass other than ctx's own is open, or fails at
// deadline or when ctx ends.
func (h *passHub) wait(ctx context.Context, deadline time.Time) error {
	for {
		cur := h.current()
		if cur == nil || passOf(ctx) == cur {
			return nil
		}
		if err := waitDone(ctx, cur.done, deadline); err != nil {
			return err
		}
	}
}

// claim makes p the open pass once no other is.
func (h *passHub) claim(ctx context.Context, p *WritePass, deadline time.Time) error {
	for {
		h.mu.Lock()
		cur := h.cur
		if cur == nil {
			h.cur = p
			h.mu.Unlock()
			return nil
		}
		h.mu.Unlock()
		if err := waitDone(ctx, cur.done, deadline); err != nil {
			return err
		}
	}
}

func waitDone(ctx context.Context, done <-chan struct{}, deadline time.Time) error {
	t := time.NewTimer(time.Until(deadline))
	defer t.Stop()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return ErrPassBusy
	}
}

// BeginPass opens a write pass and returns the context that joins it. The
// caller must hold the index lock, and ends the pass with Commit or Rollback.
func (d *DB) BeginPass(ctx context.Context) (context.Context, *WritePass, error) {
	if d.hub == nil {
		return ctx, nil, ErrNoWritePass
	}
	if passOf(ctx) != nil {
		return ctx, nil, errors.New("store: a write pass is already open in this context")
	}
	p := &WritePass{d: d, done: make(chan struct{})}
	if err := d.hub.claim(ctx, p, time.Now().Add(time.Duration(d.busyMillis)*time.Millisecond)); err != nil {
		return ctx, nil, err
	}
	// The WAL guard skips its RESTART checkpoint while a pass is open (it
	// cannot run inside the transaction), so the pass holds no guard lock:
	// Close, and a checkpoint asked for inside the pass, never wait on it.
	err := d.onWriterConn(ctx, func(c *passConn) error { return c.beginPass(ctx, p) })
	if err != nil {
		p.finish()
		return ctx, nil, fmt.Errorf("store: begin write pass: %w", err)
	}
	p.live.Store(true)
	return context.WithValue(ctx, passKey{}, p), p, nil
}

// onWriterConn runs fn on the writer connection.
func (d *DB) onWriterConn(ctx context.Context, fn func(*passConn) error) error {
	conn, err := d.writer.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	return conn.Raw(func(dc any) error {
		c, ok := dc.(*passConn)
		if !ok {
			return fmt.Errorf("store: the writer connection is a %T, not a write-pass connection", dc)
		}
		return fn(c)
	})
}

// Commit commits everything the pass wrote. Safe to call once; Rollback
// after Commit does nothing.
func (p *WritePass) Commit(ctx context.Context) error { return p.end(ctx, "COMMIT") }

// Rollback discards everything the pass wrote.
func (p *WritePass) Rollback(ctx context.Context) error { return p.end(ctx, "ROLLBACK") }

func (p *WritePass) end(ctx context.Context, stmt string) error {
	if p == nil || !p.live.Load() {
		return nil
	}
	defer p.finish()
	p.live.Store(false)
	err := p.d.onWriterConn(context.WithoutCancel(ctx), func(c *passConn) error {
		if c != p.wc || c.pass != p {
			return errPassLost
		}
		return c.endPass(stmt)
	})
	if err != nil {
		return fmt.Errorf("store: %s write pass: %w", strings.ToLower(stmt), err)
	}
	return nil
}

// finish lets the next writer in.
func (p *WritePass) finish() {
	p.once.Do(func() {
		p.d.hub.mu.Lock()
		if p.d.hub.cur == p {
			p.d.hub.cur = nil
		}
		p.d.hub.mu.Unlock()
		close(p.done)
	})
}

// CheckpointPassive runs wal_checkpoint(PASSIVE) on the writer connection:
// it copies what no reader still needs back into the database file and
// waits for no one, so the log stays bounded after a pass. Inside a write
// pass it fails at once (a checkpoint cannot run in a transaction); another
// pass of this process it waits for, as ExecWrite does.
func (d *DB) CheckpointPassive(ctx context.Context) error {
	if d.path == "" {
		return nil
	}
	if passOf(ctx) != nil {
		return errInPass
	}
	defer d.guard.exclusive()()
	var busy, logPages, done int
	return d.ScanWrite(ctx, "PRAGMA wal_checkpoint(PASSIVE)", nil, &busy, &logPages, &done)
}

// errInPass is a checkpoint asked for inside a write pass.
var errInPass = errors.New("store: a WAL checkpoint cannot run inside a write pass")

// outsidePass runs fn, a use of the writer pool that is not part of a pass
// (ctx carries none, or another store's), once no pass of this store is open:
// it waits for an open pass to end, up to the busy timeout, and runs fn again
// when a pass began in between and the writer connection refused it
// (errPassHeld).
func (d *DB) outsidePass(ctx context.Context, fn func() error) error {
	if d.hub == nil {
		return fn()
	}
	deadline := time.Now().Add(time.Duration(d.busyMillis) * time.Millisecond)
	for {
		if err := d.hub.wait(ctx, deadline); err != nil {
			return err
		}
		if err := fn(); !errors.Is(err, errPassHeld) {
			return err
		}
	}
}

// ExecWrite runs a statement on the writer connection. Under a pass's
// context it joins the pass; otherwise it waits for an open pass of this
// process to end, as BeginWrite does, and is never run inside it. Use it
// rather than Writer().ExecContext, which a pass refuses with an error.
func (d *DB) ExecWrite(ctx context.Context, query string, args ...any) (sql.Result, error) {
	var res sql.Result
	err := d.outsidePass(ctx, func() error {
		var err error
		res, err = d.Writer().ExecContext(ctx, query, args...)
		return err
	})
	return res, err
}

// WriteCount is how many rows this process has changed through the store's
// writer connection since the store was opened: SQLite's total_changes(),
// carried across a replaced connection. It counts the rows triggers change
// and those of a transaction that was rolled back, so it can say that
// writes happened which left nothing behind, never the reverse: two equal
// counts mean that nothing was written on the writer between them. It says
// nothing of another process's writes.
//
// ok is false on a store without a separate writer connection (in memory,
// single-connection), where there is no one connection to ask, and when the
// count cannot be read.
//
// It waits for a write transaction open on the writer, as a write does. A
// goroutine that holds one must not call it.
func (d *DB) WriteCount(ctx context.Context) (n int64, ok bool) {
	if d.hub == nil || d.writer == nil {
		return 0, false
	}
	err := d.onWriterConn(ctx, func(c *passConn) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		var err error
		n, err = c.totalChanges(ctx)
		return err
	})
	if err != nil {
		return 0, false
	}
	return n + d.hub.closedChanges.Load(), true
}

// ScanWrite runs a one-row query on the writer connection and scans it into
// dest, waiting for an open pass as ExecWrite does.
func (d *DB) ScanWrite(ctx context.Context, query string, args []any, dest ...any) error {
	return d.outsidePass(ctx, func() error {
		return d.Writer().QueryRowContext(ctx, query, args...).Scan(dest...)
	})
}

// connector wraps a pool's connections for write passes: the writer's, which
// hold a pass, or the reader pool's, which send a pass's reads to the writer.
func (h *passHub) connector(writer bool) func(driver.Connector) driver.Connector {
	return func(base driver.Connector) driver.Connector {
		return &passConnector{base: base, hub: h, writer: writer}
	}
}

type passConnector struct {
	base   driver.Connector
	hub    *passHub
	writer bool
}

func (c *passConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &passConn{base: conn, hub: c.hub, writer: c.writer}, nil
}

func (c *passConnector) Driver() driver.Driver { return c.base.Driver() }

// passConn is one connection of a store with a separate writer.
//
// On the writer, every driver call holds mu, because during a pass the
// reader pool's connections run the pass's reads on this connection too.
// SQLite allows statements of one connection to interleave; the driver's
// connection is used by one goroutine at a time under mu.
type passConn struct {
	base   driver.Conn
	hub    *passHub
	writer bool
	mu     sync.Mutex
	pass   *WritePass // writer only: the pass open on this connection
}

func (c *passConn) execBase(ctx context.Context, q string) error {
	e, ok := c.base.(driver.ExecerContext)
	if !ok {
		return errNotSupported
	}
	_, err := e.ExecContext(ctx, q, nil)
	return err
}

func (c *passConn) beginPass(ctx context.Context, p *WritePass) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pass != nil {
		return errPassHeld
	}
	if err := c.execBase(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	c.pass, p.wc = p, c
	return nil
}

func (c *passConn) endPass(stmt string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pass = nil
	err := c.execBase(context.Background(), stmt)
	if err != nil && stmt == "COMMIT" {
		_ = c.execBase(context.Background(), "ROLLBACK")
	}
	return err
}

// forward is the pass whose writer connection runs q, a read on this reader
// connection under ctx; nil when q runs here.
func (c *passConn) forward(ctx context.Context, q string) *passConn {
	if c.writer {
		return nil
	}
	p := passOf(ctx)
	if p == nil || p.d.hub != c.hub || !p.live.Load() || p.wc == nil || !isReadQuery(q) {
		return nil
	}
	return p.wc
}

// isReadQuery reports whether q is a query that only reads. Anything else
// (a PRAGMA among them, which sets this connection's own state) stays on the
// connection it was sent to.
func isReadQuery(q string) bool {
	for {
		q = strings.TrimLeft(q, " \t\r\n(")
		switch {
		case strings.HasPrefix(q, "--"):
			if nl := strings.IndexByte(q, '\n'); nl >= 0 {
				q = q[nl+1:]
				continue
			}
			return false
		case strings.HasPrefix(q, "/*"):
			if end := strings.Index(q[2:], "*/"); end >= 0 {
				q = q[2+end+2:]
				continue
			}
			return false
		}
		break
	}
	if len(q) < 6 {
		return false
	}
	switch strings.ToUpper(q[:6]) {
	case "SELECT", "VALUES":
		return true
	}
	return strings.EqualFold(q[:4], "WITH") && !writeSQLAnywhere(q)
}

// writeSQLAnywhere reports whether a WITH statement ends in a write.
func writeSQLAnywhere(q string) bool {
	u := strings.ToUpper(q)
	for _, w := range []string{"INSERT ", "UPDATE ", "DELETE ", "REPLACE "} {
		if strings.Contains(u, w) {
			return true
		}
	}
	return false
}

func (c *passConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *passConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if w := c.forward(ctx, query); w != nil {
		return w.PrepareContext(ctx, query)
	}
	p, ok := c.base.(driver.ConnPrepareContext)
	if !ok {
		return nil, errNotSupported
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refuse(ctx); err != nil {
		return nil, err
	}
	s, err := p.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &passStmt{stmt: s, mu: &c.mu}, nil
}

func (c *passConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pass = nil
	if c.writer {
		// What this connection changed stays in the store's write count
		// (DB.WriteCount) when a new connection takes its place.
		if n, err := c.totalChanges(context.Background()); err == nil {
			c.hub.closedChanges.Add(n)
		} else {
			c.hub.closedChanges.Add(1)
		}
	}
	return c.base.Close()
}

// totalChanges is SQLite's total_changes() on this connection: every row an
// INSERT, UPDATE or DELETE has changed on it, those of triggers and of
// transactions later rolled back included. Hold mu.
func (c *passConn) totalChanges(ctx context.Context) (int64, error) {
	q, ok := c.base.(driver.QueryerContext)
	if !ok {
		return 0, errNotSupported
	}
	rows, err := q.QueryContext(ctx, "SELECT total_changes()", nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	dest := make([]driver.Value, 1)
	if err := rows.Next(dest); err != nil {
		return 0, err
	}
	n, ok := dest[0].(int64)
	if !ok {
		return 0, fmt.Errorf("store: total_changes() is a %T", dest[0])
	}
	return n, nil
}

// Unwrap is the driver's own connection (sqlite.Limit reaches through).
func (c *passConn) Unwrap() driver.Conn { return c.base }

func (c *passConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *passConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	b, ok := c.base.(driver.ConnBeginTx)
	if !ok {
		return nil, errNotSupported
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.writer {
		mine := passOf(ctx)
		if c.pass != nil {
			if mine != c.pass {
				return nil, errPassHeld
			}
			if err := c.execBase(ctx, "SAVEPOINT "+passSavepoint); err != nil {
				return nil, err
			}
			return &savepointTx{c: c}, nil
		}
		if mine != nil && mine.d.hub == c.hub && mine.live.Load() {
			return nil, errPassLost
		}
	}
	t, err := b.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &passTx{tx: t, mu: &c.mu}, nil
}

func (c *passConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	e, ok := c.base.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refuse(ctx); err != nil {
		return nil, err
	}
	return e.ExecContext(ctx, query, args)
}

// refuse is errPassHeld for a statement on the writer, outside the pass open
// on it: run there it would join the pass's transaction, and be lost with it
// on a rollback. Callers wait and retry (DB.ExecWrite, DB.BeginWrite). Hold mu.
func (c *passConn) refuse(ctx context.Context) error {
	if c.writer && c.pass != nil && passOf(ctx) != c.pass {
		return errPassHeld
	}
	return nil
}

func (c *passConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if w := c.forward(ctx, query); w != nil {
		return w.QueryContext(ctx, query, args)
	}
	q, ok := c.base.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.refuse(ctx); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	return &passRows{rows: rows, mu: &c.mu}, nil
}

func (c *passConn) Ping(ctx context.Context) error {
	if p, ok := c.base.(driver.Pinger); ok {
		c.mu.Lock()
		defer c.mu.Unlock()
		return p.Ping(ctx)
	}
	return nil
}

func (c *passConn) ResetSession(ctx context.Context) error {
	if r, ok := c.base.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *passConn) IsValid() bool {
	if v, ok := c.base.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

// savepointTx is a write transaction inside a pass.
type savepointTx struct{ c *passConn }

func (t *savepointTx) Commit() error {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	return t.c.execBase(context.Background(), "RELEASE "+passSavepoint)
}

func (t *savepointTx) Rollback() error {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	err := t.c.execBase(context.Background(), "ROLLBACK TO "+passSavepoint)
	return errors.Join(err, t.c.execBase(context.Background(), "RELEASE "+passSavepoint))
}

type passTx struct {
	tx driver.Tx
	mu *sync.Mutex
}

func (t *passTx) Commit() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tx.Commit()
}

func (t *passTx) Rollback() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tx.Rollback()
}

type passStmt struct {
	stmt driver.Stmt
	mu   *sync.Mutex
}

func (s *passStmt) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stmt.Close()
}

func (s *passStmt) NumInput() int { return s.stmt.NumInput() }

func (s *passStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), valuesToNamed(args))
}

func (s *passStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), valuesToNamed(args))
}

func (s *passStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	e, ok := s.stmt.(driver.StmtExecContext)
	if !ok {
		return nil, errNotSupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return e.ExecContext(ctx, args)
}

func (s *passStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	q, ok := s.stmt.(driver.StmtQueryContext)
	if !ok {
		return nil, errNotSupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := q.QueryContext(ctx, args)
	if err != nil {
		return nil, err
	}
	return &passRows{rows: rows, mu: s.mu}, nil
}

func valuesToNamed(args []driver.Value) []driver.NamedValue {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return named
}

type passRows struct {
	rows driver.Rows
	mu   *sync.Mutex
}

func (r *passRows) Columns() []string { return r.rows.Columns() }

func (r *passRows) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rows.Close()
}

func (r *passRows) Next(dest []driver.Value) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rows.Next(dest)
}
