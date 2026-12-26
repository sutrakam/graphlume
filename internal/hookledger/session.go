package hookledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// FocusMaxAge is how long what an answer named stays a target for the Read
	// guard. Past it the agent has likely moved on.
	FocusMaxAge = 30 * time.Minute
	// SessionWindow bounds "earlier in this session" for the second-Read and
	// interlock questions.
	SessionWindow = 12 * time.Hour
	// maxFocus bounds the rows one answer writes.
	maxFocus = 20
)

// Focus is a place a GraphLume answer named in one session.
type Focus struct {
	Session string
	Time    time.Time
	PathKey string // PathKey of the repository-relative path
	Line    int
}

// ReadRow is one Read the session made, one the hook narrowed, or one Write
// the interlock denied (Rewritten and not Ranged: see AddWriteDeny).
type ReadRow struct {
	Session   string
	Time      time.Time
	Hash      string // FileKey of file_path, as Row.Hash for a Read
	Bytes     int64  // what the Read returned (approximate: the size of tool_response)
	Ranged    bool   // offset, limit or pages was given
	Rewritten bool   // the hook narrowed a whole-file Read to a range
	Part      Part   // the part of the file it returned; no Hash when that is not known for certain
	// FileHash is the SHA-256 of the whole file as it was then, "" when it is
	// not known. It tells a Read of the same text from one after an edit.
	FileHash string
}

// What a whole-file Read by Claude Code can return, which bounds what the Read
// guard can have kept out: the first ReadMaxLines lines; nothing but a short
// refusal for a file over ReadMaxFile bytes, or one whose first lines come to
// more than ReadMaxBytes (25,000 tokens at the ledger's 4 bytes a token).
const (
	ReadMaxLines = 2000
	ReadMaxFile  = 256 << 10
	ReadMaxBytes = 25000 * 4
)

// WrapMaxBytes is the most Claude Code shows of one command's output by
// default. Of a longer one it shows a preview and names a file.
const WrapMaxBytes = 30000

// WrapReturn is what an agent would have been shown of a command's output of
// size bytes: all of it, up to WrapMaxBytes.
func WrapReturn(size int64) int64 { return min(max(size, 0), WrapMaxBytes) }

// ReadReturn is the bytes a whole-file Read of a file of size bytes in lines
// lines would have returned: all of it, its first ReadMaxLines lines (taken
// as their share of the bytes), or 0 when Claude Code refuses the Read for
// its size.
func ReadReturn(size int64, lines int) int64 {
	if size <= 0 || lines <= 0 || size > ReadMaxFile {
		return 0
	}
	got := size
	if lines > ReadMaxLines {
		got = size * ReadMaxLines / int64(lines)
	}
	if got > ReadMaxBytes {
		return 0
	}
	return got
}

// FileKey is how the ledger names the file a Read or a Write is of: the
// SHA-256 of its absolute path, cleaned, with the links of the part that
// exists resolved. base is the directory a relative path is taken from (the
// call's cwd). So "big.go", "./big.go", the absolute path and a path through
// a linked directory are one key, and the Write interlock and the second-Read
// rule see one file. For an absolute, clean path with no link in it the key
// is Hash of the path as given, which is what earlier builds kept.
func FileKey(base, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return Hash(resolveExisting(filepath.Clean(p)))
}

// resolveExisting resolves the links of the longest part of p that exists and
// keeps the rest as written, so a file not yet created has a key too.
func resolveExisting(p string) string {
	var tail []string
	for cur := p; ; {
		if _, err := os.Lstat(cur); err == nil {
			r, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return p
			}
			return filepath.Join(append([]string{r}, tail...)...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
}

// PathKey is how a repository-relative path is kept: its SHA-256.
func PathKey(rel string) string {
	return Hash("path\x00" + filepath.ToSlash(filepath.Clean(rel)))
}

// missingTable reports the error of a query on a ledger written by v1, which
// has no session tables. It means "nothing recorded", not a failure.
func missingTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table")
}

// missingColumn reports the error of a query on a ledger an earlier build
// wrote and this one has only read.
func missingColumn(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such column")
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// AddFocus writes the places one answer named, at most maxFocus.
func (l *Ledger) AddFocus(ctx context.Context, fs []Focus) error {
	return l.inTx(ctx, func(l *Ledger) error {
		for _, f := range fs[:min(len(fs), maxFocus)] {
			if f.Line <= 0 || len(f.PathKey) != 64 {
				continue
			}
			if _, err := l.exec(ctx, `INSERT INTO hook_focus (session_id, ts, path_hash, line) VALUES (?, ?, ?, ?)`,
				session(f.Session), f.Time.Unix(), f.PathKey, f.Line); err != nil {
				return err
			}
		}
		return nil
	})
}

// AddRead writes one read row.
func (l *Ledger) AddRead(ctx context.Context, r ReadRow) error {
	_, err := l.exec(ctx, `INSERT INTO hook_reads (session_id, ts, path_hash, bytes, ranged, rewritten, file_hash) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		session(r.Session), r.Time.Unix(), r.Hash, max(r.Bytes, 0), bit(r.Ranged), bit(r.Rewritten), r.FileHash)
	if err != nil || r.Part.Hash == "" {
		return err
	}
	return l.addShown(ctx, r)
}

// LastFocus is the first place the session's newest answer named in the file,
// if that answer was at or after since.
func (l *Ledger) LastFocus(ctx context.Context, sess, pathKey string, since time.Time) (Focus, bool, error) {
	var f Focus
	var ts int64
	err := l.db.QueryRowContext(ctx, `SELECT ts, line FROM hook_focus
		WHERE session_id = ? AND path_hash = ? AND ts >= ?
		ORDER BY ts DESC, id ASC LIMIT 1`, session(sess), pathKey, since.Unix()).Scan(&ts, &f.Line)
	if err != nil {
		if missingTable(err) || errors.Is(err, sql.ErrNoRows) {
			return Focus{}, false, nil
		}
		return Focus{}, false, err
	}
	f.Session, f.Time, f.PathKey = session(sess), time.Unix(ts, 0), pathKey
	return f, true, nil
}

// DeniedRead reports a whole-file Read of this path that the Read guard
// answered (denied or narrowed) in this session at or after since.
func (l *Ledger) DeniedRead(ctx context.Context, sess, hash string, since time.Time) (bool, error) {
	var n int
	err := l.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hook_rewrites
		WHERE session_id = ? AND orig_cmd_hash = ? AND tool_name = 'Read' AND route_target = ? AND ts >= ?)`,
		session(sess), hash, RouteRead, since.Unix()).Scan(&n)
	return n == 1, err
}

// NarrowedUnread reports a Read of this path that the hook narrowed, with no
// whole-file Read of it by the session afterwards. A whole-file Read by a
// helper agent of the session counts: a resident hook from an earlier install
// cannot say which agent it narrowed for.
func (l *Ledger) NarrowedUnread(ctx context.Context, sess, hash string) (bool, error) {
	var n int
	err := l.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hook_reads w
		WHERE w.session_id = ? AND w.path_hash = ? AND w.rewritten = 1
		  AND NOT EXISTS (SELECT 1 FROM hook_reads f
		                   WHERE (f.session_id = w.session_id OR instr(f.session_id, w.session_id || '_sub_') = 1) AND f.path_hash = w.path_hash
		                     AND f.ranged = 0 AND f.rewritten = 0 AND f.id > w.id))`,
		session(sess), hash).Scan(&n)
	if missingTable(err) {
		return false, nil
	}
	return n == 1, err
}

// AddWriteDeny notes that the interlock denied a Write of this file. It is a
// hook_reads row with rewritten set and ranged not, a pair no Read writes: the
// file stays narrowed and unread, and WriteDenied finds the row.
func (l *Ledger) AddWriteDeny(ctx context.Context, sess string, t time.Time, hash string) error {
	return l.AddRead(ctx, ReadRow{Session: sess, Time: t, Hash: hash, Rewritten: true})
}

// WriteDenied reports a Write of this file that the interlock denied since
// the hook last narrowed a Read of it.
func (l *Ledger) WriteDenied(ctx context.Context, sess, hash string) (bool, error) {
	var n int
	err := l.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hook_reads d
		WHERE d.session_id = ? AND d.path_hash = ? AND d.rewritten = 1 AND d.ranged = 0
		  AND d.id > COALESCE((SELECT MAX(w.id) FROM hook_reads w
		                        WHERE w.session_id = d.session_id AND w.path_hash = d.path_hash
		                          AND w.rewritten = 1 AND w.ranged = 1), 0))`,
		session(sess), hash).Scan(&n)
	if missingTable(err) {
		return false, nil
	}
	return n == 1, err
}

// ReadsSince are the read rows at or after t, oldest first.
func (l *Ledger) ReadsSince(ctx context.Context, t time.Time) ([]ReadRow, error) {
	const query = `SELECT session_id, ts, path_hash, bytes, ranged, rewritten, %s FROM hook_reads WHERE ts >= ? ORDER BY ts, id`
	rows, err := l.db.QueryContext(ctx, fmt.Sprintf(query, "file_hash"), t.Unix())
	if missingColumn(err) {
		rows, err = l.db.QueryContext(ctx, fmt.Sprintf(query, "''"), t.Unix())
	}
	if missingTable(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReadRow
	for rows.Next() {
		var r ReadRow
		var ts int64
		var ranged, rewritten int
		if err := rows.Scan(&r.Session, &ts, &r.Hash, &r.Bytes, &ranged, &rewritten, &r.FileHash); err != nil {
			return nil, err
		}
		r.Time, r.Ranged, r.Rewritten = time.Unix(ts, 0), ranged == 1, rewritten == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// RecordFocus opens the ledger, writes fs and closes it; dropped silently on
// any failure, as Record is.
func RecordFocus(ctx context.Context, root string, fs []Focus) {
	if len(fs) == 0 {
		return
	}
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	_ = l.AddFocus(ctx, fs)
}

// RecordRead opens the ledger, writes r and closes it, best effort.
func RecordRead(ctx context.Context, root string, r ReadRow) {
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	_ = l.AddRead(ctx, r)
}

// Kinds of hook_searches row.
const (
	SearchKindSearch = "search"
	SearchKindGraph  = "graph"
)

// AddSearch writes one search or one GraphLume call of a session.
func (l *Ledger) AddSearch(ctx context.Context, sess string, t time.Time, kind string) error {
	_, err := l.exec(ctx, `INSERT INTO hook_searches (session_id, ts, kind) VALUES (?, ?, ?)`,
		session(sess), t.Unix(), kind)
	return err
}

// SearchesSinceGraph counts the session's searches after its last GraphLume
// call, within the session window.
func (l *Ledger) SearchesSinceGraph(ctx context.Context, sess string, now time.Time) (int, error) {
	var n int
	err := l.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM hook_searches s
		WHERE s.session_id = ? AND s.kind = 'search' AND s.ts >= ?
		  AND s.id > COALESCE((SELECT MAX(g.id) FROM hook_searches g WHERE g.session_id = s.session_id AND g.kind = 'graph'), 0)`,
		session(sess), now.Add(-SessionWindow).Unix()).Scan(&n)
	if missingTable(err) {
		return 0, nil
	}
	return n, err
}

// RecordGraph notes a GraphLume call of the session, best effort.
func RecordGraph(ctx context.Context, root, sess string, t time.Time) {
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	_ = l.AddSearch(ctx, sess, t, SearchKindGraph)
}

// SearchAnswered is whether the hook added the index's answer to a search of
// the session's after since. Times are kept to the second, so an answer in
// since's own second does not count.
func (l *Ledger) SearchAnswered(ctx context.Context, sess string, since time.Time) (bool, error) {
	var yes bool
	err := l.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hook_rewrites
		WHERE session_id = ? AND ts > ? AND exit_code IS NULL AND compressed_bytes > 0
		  AND (route_target = ? OR (route_target = ? AND tool_name = 'Bash')))`,
		session(sess), since.Unix(), RouteGrep, RoutePassthrough).Scan(&yes)
	return yes, err
}
