package hookledger

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ShownMaxAge is how long a Read's result is taken to be still in front of the
// agent. A compaction drops it sooner (ForgetShown).
const ShownMaxAge = 30 * time.Minute

// Part is the part of a file a Read returned: the offset and limit it asked
// for (0 for one not given) and the SHA-256 of the lines it got.
type Part struct {
	Offset, Limit int
	Hash          string
}

// addShown keeps the part of the file that r returned.
func (l *Ledger) addShown(ctx context.Context, r ReadRow) error {
	_, err := l.db.ExecWrite(ctx, `INSERT INTO hook_shown (session_id, ts, path_hash, first, lines, content_hash, bytes) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		session(r.Session), r.Time.Unix(), r.Hash, r.Part.Offset, r.Part.Limit, r.Part.Hash, max(r.Bytes, 0))
	return err
}

// Shown is what the session's last Read of this part of the file returned, if
// that was at or after since and no Read of the file was answered by the Read
// guard afterwards: an agent told once that it has the text already, and
// asking again, wants the text.
func (l *Ledger) Shown(ctx context.Context, sess, pathHash string, offset, limit int, since time.Time) (contentHash string, bytes int64, ok bool, err error) {
	err = l.db.QueryRowContext(ctx, `SELECT s.content_hash, s.bytes FROM hook_shown s
		WHERE s.session_id = ? AND s.path_hash = ? AND s.first = ? AND s.lines = ? AND s.ts >= ?
		  AND NOT EXISTS (SELECT 1 FROM hook_rewrites w
		                   WHERE w.session_id = s.session_id AND w.orig_cmd_hash = s.path_hash
		                     AND w.tool_name = 'Read' AND w.route_target = ? AND w.ts >= s.ts)
		ORDER BY s.id DESC LIMIT 1`, session(sess), pathHash, offset, limit, since.Unix(), RouteRead).Scan(&contentHash, &bytes)
	if missingTable(err) || errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	return contentHash, bytes, err == nil, err
}

// ForgetShown drops what the session's Reads returned: its context was
// compacted or cleared, so it holds none of it for certain.
func ForgetShown(ctx context.Context, root, sess string) {
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	defer func() { _ = l.Close() }()
	_, _ = l.db.ExecWrite(ctx, `DELETE FROM hook_shown WHERE session_id = ?`, session(sess))
}
