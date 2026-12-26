// Package hookledger records what the Claude Code hook did: which route a tool
// call took, and what a wrapped command's output was reduced to.
//
// A row holds a SHA-256 of the command, labels, byte counts, an exit code and
// the path of a local log: never a command, a prompt or file contents. Writing
// is best effort. A row that cannot be written within a few milliseconds is
// dropped, because a tool call must not wait for bookkeeping.
package hookledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// File is the ledger's name under .graphlume.
const File = "hooks.db"

// Routes a tool call can take.
const (
	RouteWrap        = "wrap_compress"
	RouteDiff        = "semantic_diff"
	RouteRead        = "read_guard"
	RouteGrep        = "grep_guard"
	RoutePassthrough = "passthrough"
)

const (
	// busy is how long a write waits for another process's.
	busy = 5 * time.Millisecond
	// KeepDays is how long rows are kept: gain counts savings over them.
	KeepDays = 90
	// sessionKeep is how long the rows only a running session is asked about
	// are kept. No question looks back further than SessionWindow, and one
	// GraphLume answer writes up to maxFocus of them.
	sessionKeep = 2 * SessionWindow
	// pruneOnOpen is how many of a table's oldest rows one open looks at, so
	// that a ledger with months of rows to drop costs a tool call no more than
	// a few milliseconds and is caught up with over the next calls.
	pruneOnOpen = 500
	// pruneBatch is how many rows one statement of Prune deletes: time spent
	// before a deadline is then not lost with it.
	pruneBatch = 2000
	// maxSession bounds a session id, which comes from outside.
	maxSession = 64
)

// Row is one line of the ledger. ExitCode is nil on a routing decision and
// set on a wrapped command that ran.
type Row struct {
	Session    string
	Time       time.Time
	Tool       string
	Hash       string
	Route      string
	Raw        int64
	Compressed int64
	ExitCode   *int
	TeePath    string
	// Rewritten marks a Read the hook narrowed; Record then also arms the
	// Write interlock with a hook_reads row. Not a column of hook_rewrites.
	Rewritten bool
	// WriteDenied marks a Write the interlock denied. Record keeps it as a
	// hook_reads row only (AddWriteDeny): it is a guard, not a saving, and
	// has no line in hook_rewrites.
	WriteDenied bool
	// Search marks a Grep, a Glob or a Bash search: Record then also counts
	// it toward the session's searches since its last GraphLume call.
	Search bool
}

// Hash is the SHA-256 of a command, the only form in which one is kept.
func Hash(command string) string {
	sum := sha256.Sum256([]byte(command))
	return hex.EncodeToString(sum[:])
}

// Path is the ledger of the project at root.
func Path(root string) string { return filepath.Join(root, ".graphlume", File) }

// session keeps the characters a session id is made of.
func session(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, s)
	return s[:min(len(s), maxSession)]
}

// SessionKey is a session id as the ledger keeps it.
func SessionKey(s string) string { return session(s) }

// Ledger is an open hooks.db. With tx set its writes go into that
// transaction (see inTx).
type Ledger struct {
	db *store.DB
	tx *sql.Tx
}

// exec runs one write.
func (l *Ledger) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if l.tx != nil {
		return l.tx.ExecContext(ctx, query, args...)
	}
	return l.db.ExecWrite(ctx, query, args...)
}

// inTx runs write on a ledger whose writes are one transaction, kept when
// write returns nil: a commit for each row is what writing many of them costs.
func (l *Ledger) inTx(ctx context.Context, write func(*Ledger) error) error {
	tx, err := l.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	if err := write(&Ledger{db: l.db, tx: tx}); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// safe refuses a ledger that is not a file of the project's own. A checkout
// can hold a link in place of the directory, the file or either of the files
// SQLite keeps beside it, and opening one would create or change a database
// somewhere else. It also refuses a path with characters SQLite reads as
// something other than a file name.
func safe(root string) error {
	if strings.ContainsAny(root, "?#%") {
		return fmt.Errorf("%s: SQLite would misread this path", root)
	}
	if fi, err := os.Lstat(filepath.Dir(Path(root))); err == nil && !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", filepath.Dir(Path(root)))
	}
	for _, ext := range []string{"", "-wal", "-shm", "-journal"} {
		if fi, err := os.Lstat(Path(root) + ext); err == nil && !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", Path(root)+ext)
		}
	}
	return nil
}

// Open opens the ledger of the project at root, creating it if needed.
func Open(ctx context.Context, root string) (*Ledger, error) { return openWait(ctx, root, busy) }

// openWait is Open with writes that wait up to wait for another process's.
func openWait(ctx context.Context, root string, wait time.Duration) (*Ledger, error) {
	if err := safe(root); err != nil {
		return nil, err
	}
	// A process that died between creating the file and its first page leaves
	// an empty one, which SQLite's caller refuses. One a moment old is another
	// process's, being created now.
	if fi, err := os.Lstat(Path(root)); err == nil && fi.Size() == 0 && time.Since(fi.ModTime()) > time.Minute {
		_ = os.Remove(Path(root))
	}
	db, err := openCreated(ctx, wait, func() (*store.DB, error) { return store.OpenHooksDB(ctx, Path(root), wait) })
	if err != nil {
		return nil, err
	}
	l := &Ledger{db: db}
	// What the hook spooled comes first, so the ledger reads in the order
	// things happened (spool.go).
	l.drain(ctx, root)
	l.pruneOldest(ctx, time.Now())
	return l, nil
}

// createWait is how long an open waits for the first page of a ledger that
// another process is creating in place, as an earlier build does (see
// store.OpenHooksDB). SQLite writes it within a few milliseconds.
const createWait = 100 * time.Millisecond

// openCreated is open, tried again while another process is creating the
// file. Two agents that start together both open the ledger for the first
// time, and the second could find the file the first had just made still
// empty, and report it as corrupt, or be refused the switch to WAL, for which
// SQLite does not wait. An empty file is given createWait at least; a busy one
// only wait, which for the hook is short because it spools instead.
func openCreated(ctx context.Context, wait time.Duration, open func() (*store.DB, error)) (*store.DB, error) {
	for start := time.Now(); ; {
		db, err := open()
		spent := time.Since(start)
		switch {
		case errors.Is(err, store.ErrEmptyFile) && spent < max(wait, createWait):
		case store.IsBusy(err) && spent < wait:
		default:
			return db, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Millisecond):
		}
	}
}

// OpenReadOnly opens an existing ledger; a missing one is fs.ErrNotExist, and
// so is one that holds nothing yet, not even its tables.
func OpenReadOnly(ctx context.Context, root string) (*Ledger, error) {
	if err := safe(root); err != nil {
		return nil, err
	}
	if spoolPending(root) {
		// Rows the hook spooled are part of what a reader asks about. Moving
		// them needs a writable handle; when that fails (a read-only
		// checkout) the reader sees the ledger without them.
		if l, err := Open(ctx, root); err == nil {
			_ = l.Close()
		}
	}
	db, err := openCreated(ctx, 0, func() (*store.DB, error) { return store.OpenHooksDBReadOnly(ctx, Path(root)) })
	if errors.Is(err, store.ErrEmptyFile) {
		return nil, fmt.Errorf("%w: %w", fs.ErrNotExist, err)
	}
	if err != nil {
		return nil, err
	}
	return &Ledger{db: db}, nil
}

// Close closes the ledger.
func (l *Ledger) Close() error { return l.db.Close() }

// Add writes one row.
func (l *Ledger) Add(ctx context.Context, r Row) error {
	var exit sql.NullInt64
	if r.ExitCode != nil {
		exit = sql.NullInt64{Int64: int64(*r.ExitCode), Valid: true}
	}
	_, err := l.exec(ctx, `INSERT INTO hook_rewrites
		(session_id, ts, tool_name, orig_cmd_hash, route_target, raw_bytes, compressed_bytes, exit_code, tee_path)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		session(r.Session), r.Time.Unix(), r.Tool, r.Hash, r.Route, r.Raw, r.Compressed, exit, r.TeePath)
	return err
}

// kept is how long each table's rows are.
var kept = []struct {
	table string
	keep  time.Duration
}{
	{"hook_focus", sessionKeep},
	{"hook_shown", sessionKeep},
	{"hook_searches", sessionKeep},
	{"hook_reads", KeepDays * 24 * time.Hour},
	{"hook_rewrites", KeepDays * 24 * time.Hour},
	{"telemetry_events", KeepDays * 24 * time.Hour},
	{"hook_repeats", KeepDays * 24 * time.Hour},
}

// Prune deletes the rows kept for longer than their table keeps them.
func (l *Ledger) Prune(ctx context.Context, now time.Time) error {
	for _, k := range kept {
		for {
			res, err := l.exec(ctx, `DELETE FROM `+k.table+` WHERE id IN (SELECT id FROM `+k.table+` WHERE ts < ? LIMIT ?)`,
				now.Add(-k.keep).Unix(), pruneBatch)
			if missingTable(err) {
				break
			}
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n < pruneBatch {
				break
			}
		}
	}
	return nil
}

// pruneOldest is Prune over the first pruneOnOpen rows of each table, for
// every open: rows are written in the order of their time, so the oldest come
// first, and one read says that there is nothing to drop. Best effort.
func (l *Ledger) pruneOldest(ctx context.Context, now time.Time) {
	var due []string
	for _, k := range kept {
		due = append(due, fmt.Sprintf(`COALESCE((SELECT ts FROM %s ORDER BY id LIMIT 1) < %d, 0)`, k.table, now.Add(-k.keep).Unix()))
	}
	var any bool
	if err := l.db.QueryRowContext(ctx, `SELECT `+strings.Join(due, " OR ")).Scan(&any); err != nil || !any {
		return
	}
	_ = l.inTx(ctx, func(l *Ledger) error {
		for _, k := range kept {
			if _, err := l.exec(ctx, `DELETE FROM `+k.table+` WHERE ts < ? AND id IN (SELECT id FROM `+k.table+` ORDER BY id LIMIT ?)`,
				now.Add(-k.keep).Unix(), pruneOnOpen); err != nil {
				return err
			}
		}
		return nil
	})
}

// Record opens the ledger, writes one row and closes it. It is dropped
// silently when the project has no .graphlume directory, the file is locked
// or anything else fails.
func Record(ctx context.Context, root string, r Row) {
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	_ = l.apply(ctx, r)
}

// apply writes what one decision leaves behind: its hook_rewrites row, and
// the session rows that go with it. The first error is returned; the rows
// after a failed one are still attempted, as Record always did.
func (l *Ledger) apply(ctx context.Context, r Row) error {
	if r.WriteDenied {
		return l.AddWriteDeny(ctx, r.Session, r.Time, r.Hash)
	}
	err := l.Add(ctx, r)
	if r.Search {
		if e := l.AddSearch(ctx, r.Session, r.Time, SearchKindSearch); err == nil {
			err = e
		}
	}
	if r.Tool == "Read" && r.Rewritten {
		if e := l.AddRead(ctx, ReadRow{Session: r.Session, Time: r.Time, Hash: r.Hash, Ranged: true, Rewritten: true}); err == nil {
			err = e
		}
	}
	return err
}

// Since returns the rows written at or after t, oldest first.
func (l *Ledger) Since(ctx context.Context, t time.Time) ([]Row, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT session_id, ts, tool_name, orig_cmd_hash, route_target,
		raw_bytes, compressed_bytes, exit_code, tee_path FROM hook_rewrites WHERE ts >= ? ORDER BY ts, id`, t.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		var ts int64
		var exit sql.NullInt64
		if err := rows.Scan(&r.Session, &ts, &r.Tool, &r.Hash, &r.Route, &r.Raw, &r.Compressed, &exit, &r.TeePath); err != nil {
			return nil, err
		}
		r.Time = time.Unix(ts, 0)
		if exit.Valid {
			n := int(exit.Int64)
			r.ExitCode = &n
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Health is SQLite's own quick check and the journal mode in force.
func (l *Ledger) Health(ctx context.Context) (quickCheck, journal string, err error) {
	if err = l.db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&quickCheck); err != nil {
		return "", "", err
	}
	err = l.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal)
	return quickCheck, journal, err
}
