package sharedstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
)

// Advisory locks: what an agent says it is about to change, where the agents
// in the repository's other worktrees can see it before they start on the
// same code. A lock stops nobody. It is a row with an expiry, so one left
// behind by an agent that died is gone by itself, and its id is made here:
// the holder passes the id to extend or release it, and no session is kept.
//
// They are not in a worktree's index.db, which the other worktrees do not
// read, but in one file per repository beside the shared indexes, named by a
// hash of the git directory the worktrees share.

const (
	// locksDir holds the lock files, under BaseDir.
	locksDir = "locks"
	// LockTTL is how long a lock lasts when the caller does not say.
	LockTTL = 30 * time.Minute
	// MaxLockTTL bounds what a caller may ask for.
	MaxLockTTL = 24 * time.Hour
	// MaxLockTargets bounds one call.
	MaxLockTargets = 50
	// maxLockNote bounds the note, in characters.
	maxLockNote = 200
	// maxLockPath bounds a target, in bytes.
	maxLockPath = 1024
	// maxLockSymbol bounds the symbol, in bytes.
	maxLockSymbol = 256
	// lockBusy is how long a write waits for another process's.
	lockBusy = 5 * time.Second
)

// ErrLockNotHeld is the answer for an id that names no live lock.
var ErrLockNotHeld = errors.New("no lock is held under that id")

// ErrLockTarget marks a target, note or duration that cannot be taken.
var ErrLockTarget = errors.New("cannot be locked")

// locksDDL is the schema of a lock file. A lock on several targets is several
// rows with one id.
const locksDDL = `
CREATE TABLE IF NOT EXISTS agent_locks (
    lock_id    TEXT    NOT NULL,
    path       TEXT    NOT NULL,
    symbol     TEXT    NOT NULL DEFAULT '',
    worktree   TEXT    NOT NULL,
    note       TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (lock_id, path, symbol)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_agent_locks_expires ON agent_locks(expires_at);
`

// LockTarget is what a lock covers: a file, a directory (a path ending in a
// slash), or one symbol of a file.
type LockTarget struct {
	Path   string `json:"path"`
	Symbol string `json:"symbol,omitempty"`
}

// String is the target as path or path::symbol.
func (t LockTarget) String() string {
	if t.Symbol != "" {
		return t.Path + "::" + t.Symbol
	}
	return t.Path
}

// overlaps reports whether a change under one target can touch the other.
func (t LockTarget) overlaps(o LockTarget) bool {
	if t.Path == o.Path {
		return t.Symbol == "" || o.Symbol == "" || t.Symbol == o.Symbol
	}
	under := func(dir, p string) bool {
		return dir == "./" || (strings.HasSuffix(dir, "/") && strings.HasPrefix(p, dir))
	}
	return under(t.Path, o.Path) || under(o.Path, t.Path)
}

// Lock is one locked target.
type Lock struct {
	ID string `json:"lock_id"`
	LockTarget
	// Worktree is the top of the working tree the holder works in.
	Worktree string    `json:"worktree"`
	Note     string    `json:"note,omitempty"`
	Created  time.Time `json:"created_at"`
	Expires  time.Time `json:"expires_at"`
}

// Locks is one repository's lock file.
type Locks struct{ db *store.DB }

// LocksPath is the lock file of the repository whose worktrees share the git
// directory commonDir (for a directory outside git, the directory itself).
func LocksPath(commonDir string) (string, error) {
	base := BaseDir()
	if base == "" {
		return "", errors.New("no lock file: GraphLume has no home directory (set HOME)")
	}
	sum := sha256.Sum256([]byte("graphlume locks v1\x00" + commonDir))
	return filepath.Join(base, locksDir, hex.EncodeToString(sum[:16])+".db"), nil
}

// OpenLocks opens the lock file for commonDir, creating it if needed.
func OpenLocks(ctx context.Context, commonDir string) (*Locks, error) {
	p, err := LocksPath(commonDir)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", dir, err)
	}
	if err := checkLockFile(p); err != nil && !isNotExist(err) {
		return nil, err
	}
	// The file is made under a lock of its own: another process that opened it
	// between its creation and its first page would take it for a damaged one.
	if emptyFile(p) {
		making, err := lockfile.Within(ctx, p+".making", lockBusy)
		if err != nil {
			return nil, fmt.Errorf("create the lock file: %w", err)
		}
		defer func() { _ = making.Unlock() }()
		if fi, err := os.Lstat(p); err == nil && fi.Size() == 0 {
			_ = os.Remove(p) // left by a process that died making it
		}
	}
	db, err := store.Open(ctx, store.Options{Path: p, BusyTimeout: lockBusy, SingleConn: true})
	if err != nil {
		return nil, fmt.Errorf("open the lock file: %w", err)
	}
	// Written only when missing, so an ordinary open takes no write lock.
	if _, err := db.ExecContext(ctx, `SELECT 1 FROM agent_locks LIMIT 0`); err != nil {
		if _, err := db.ExecWrite(ctx, locksDDL); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("create the lock table: %w", err)
		}
	}
	return &Locks{db: db}, nil
}

// emptyFile reports a file that is missing or has nothing in it yet.
func emptyFile(p string) bool {
	fi, err := os.Lstat(p)
	return err != nil || fi.Size() == 0
}

// checkLockFile refuses a lock file that another user could have put there.
func checkLockFile(p string) error {
	for _, d := range []string{filepath.Dir(filepath.Dir(p)), filepath.Dir(p)} {
		if err := checkDir(d); err != nil {
			return err
		}
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", p)
	}
	return checkOwner(p, fi)
}

// LiveLocks reads the locks held in the repository at now without creating
// anything: a repository nobody has locked anything in has none.
func LiveLocks(ctx context.Context, commonDir string, now time.Time) ([]Lock, error) {
	p, err := LocksPath(commonDir)
	if err != nil {
		return nil, err
	}
	if err := checkLockFile(p); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if emptyFile(p) {
		return nil, nil // another process is creating the file
	}
	db, err := store.Open(ctx, store.Options{Path: p, ReadOnly: true, SingleConn: true, FastReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("open the lock file: %w", err)
	}
	defer func() { _ = db.Close() }()
	locks, err := liveLocks(ctx, db, now)
	if err != nil && strings.Contains(err.Error(), "no such table") {
		return nil, nil // another process is creating the file
	}
	return locks, err
}

// Close closes the lock file.
func (l *Locks) Close() error { return l.db.Close() }

type lockQuerier interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func liveLocks(ctx context.Context, q lockQuerier, now time.Time) ([]Lock, error) {
	rows, err := q.QueryContext(ctx, `SELECT lock_id, path, symbol, worktree, note, created_at, expires_at
		FROM agent_locks WHERE expires_at > ? ORDER BY path, symbol, created_at, lock_id`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Lock
	for rows.Next() {
		var k Lock
		var created, expires int64
		if err := rows.Scan(&k.ID, &k.Path, &k.Symbol, &k.Worktree, &k.Note, &created, &expires); err != nil {
			return nil, err
		}
		k.Created, k.Expires = time.Unix(created, 0).UTC(), time.Unix(expires, 0).UTC()
		out = append(out, k)
	}
	return out, rows.Err()
}

// LockRequest asks for a lock on every target, or for more time on one held.
type LockRequest struct {
	// ID is a lock already held: its targets are extended, and Targets are
	// added to it. Empty makes a new lock.
	ID       string
	Targets  []LockTarget
	Worktree string
	Note     string
	TTL      time.Duration
}

// Acquire takes every target of r or none. When live locks under another id
// overlap one, they are returned as conflicts and nothing is written.
func (l *Locks) Acquire(ctx context.Context, r LockRequest, now time.Time) (held, conflicts []Lock, err error) {
	if r.TTL == 0 {
		r.TTL = LockTTL
	}
	if r.TTL < time.Minute || r.TTL > MaxLockTTL {
		return nil, nil, fmt.Errorf("%w: a lock lasts from 1 minute to %d hours", ErrLockTarget, MaxLockTTL/time.Hour)
	}
	if len(r.Targets) > MaxLockTargets || (len(r.Targets) == 0 && r.ID == "") {
		return nil, nil, fmt.Errorf("%w: name 1 to %d targets", ErrLockTarget, MaxLockTargets)
	}
	targets := make([]LockTarget, len(r.Targets))
	for i, t := range r.Targets {
		if targets[i], err = cleanTarget(t); err != nil {
			return nil, nil, err
		}
	}
	note := strings.Join(strings.Fields(r.Note), " ")
	if utf8.RuneCountInString(note) > maxLockNote {
		return nil, nil, fmt.Errorf("%w: the note is over %d characters", ErrLockTarget, maxLockNote)
	}
	note, _ = security.Redact(note)

	// BeginWrite takes the write lock first, so two agents asking for one
	// file at once are answered one after the other.
	tx, err := l.db.BeginWrite(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_locks WHERE expires_at <= ?`, now.Unix()); err != nil {
		return nil, nil, err
	}
	live, err := liveLocks(ctx, tx, now)
	if err != nil {
		return nil, nil, err
	}
	id, known := r.ID, false
	for _, k := range live {
		if k.ID == id && id != "" {
			known = true
			continue
		}
		for _, t := range targets {
			if t.overlaps(k.LockTarget) {
				conflicts = append(conflicts, k)
				break
			}
		}
	}
	if id != "" && !known {
		return nil, nil, ErrLockNotHeld
	}
	if len(conflicts) > 0 {
		return nil, conflicts, nil
	}
	if id == "" {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, nil, err
		}
		id = "lock-" + hex.EncodeToString(b[:])
	}
	expires := now.Add(r.TTL).Unix()
	if known {
		if _, err := tx.ExecContext(ctx, `UPDATE agent_locks SET expires_at = ? WHERE lock_id = ?`, expires, id); err != nil {
			return nil, nil, err
		}
	}
	for _, t := range targets {
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_locks (lock_id, path, symbol, worktree, note, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO UPDATE SET note = excluded.note`,
			id, t.Path, t.Symbol, r.Worktree, note, now.Unix(), expires); err != nil {
			return nil, nil, err
		}
	}
	if live, err = liveLocks(ctx, tx, now); err != nil {
		return nil, nil, err
	}
	for _, k := range live {
		if k.ID == id {
			held = append(held, k)
		}
	}
	return held, nil, tx.Commit()
}

// Release gives up the lock id and reports how many targets it held.
func (l *Locks) Release(ctx context.Context, id string, now time.Time) (int, error) {
	res, err := l.db.ExecWrite(ctx, `DELETE FROM agent_locks WHERE lock_id = ? AND expires_at > ?`, id, now.Unix())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = ErrLockNotHeld
	}
	return int(n), err
}

// LocksElsewhere are the locks in live, held in another worktree than
// worktree, on something a change to one of paths can touch.
func LocksElsewhere(live []Lock, worktree string, paths []string) []Lock {
	var out []Lock
	for _, k := range live {
		if k.Worktree == worktree {
			continue
		}
		for _, p := range paths {
			if k.overlaps(LockTarget{Path: p}) {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

// OutsidePath reports a path that is not one below the directory it is
// relative to: an absolute one, on any system, or one that climbs out.
func OutsidePath(p string) bool {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	drive := len(p) >= 2 && p[1] == ':' && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z')
	clean := path.Clean(p)
	return path.IsAbs(p) || drive || clean == ".." || strings.HasPrefix(clean, "../")
}

// cleanTarget is t with a clean slash path relative to the repository's top.
// Agents in other worktrees are shown both parts, so a symbol is one word and
// neither may hold a credential.
func cleanTarget(t LockTarget) (LockTarget, error) {
	p := strings.ReplaceAll(strings.TrimSpace(t.Path), `\`, "/")
	dir := strings.HasSuffix(p, "/")
	bad := func(s string) bool {
		return len(s) > maxLockPath || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl)
	}
	sym := strings.TrimSpace(t.Symbol)
	if p == "" || bad(p) || OutsidePath(p) {
		return t, fmt.Errorf("%w: give a path inside the repository", ErrLockTarget)
	}
	if bad(sym) || len(sym) > maxLockSymbol || strings.ContainsFunc(sym, unicode.IsSpace) {
		return t, fmt.Errorf("%w: name a symbol as the index does, one word of at most %d bytes, or lock its file", ErrLockTarget, maxLockSymbol)
	}
	for _, s := range []string{p, sym} {
		if _, found := security.Redact(s); len(found) > 0 {
			return t, fmt.Errorf("%w: the name looks like a credential", ErrLockTarget)
		}
	}
	p = path.Clean(p)
	if dir || p == "." {
		if sym != "" {
			return t, fmt.Errorf("%w: a symbol is in a file, not a directory", ErrLockTarget)
		}
		p += "/"
	}
	return LockTarget{Path: p, Symbol: sym}, nil
}

// LockAdvice says each lock in one line, the first n and a count of the rest.
// The note is left out: it is another agent's text. So is a path, which is
// quoted when it holds a space and could be read as a sentence.
func LockAdvice(locks []Lock, n int) []string {
	var out []string
	for i, k := range locks {
		if i == n {
			return append(out, fmt.Sprintf("%d more locks held in other worktrees cover this code.", len(locks)-n))
		}
		target := k.LockTarget.String()
		if strings.ContainsFunc(target, unicode.IsSpace) {
			target = strconv.Quote(target)
		}
		out = append(out, fmt.Sprintf("Locked elsewhere: an agent in worktree %s holds a lock on %s until %s.", k.Worktree, target, k.Expires.Format("15:04 MST")))
	}
	return out
}
