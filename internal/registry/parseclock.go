package registry

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// ClockStopsBeforeSkip is how many parses in a row the wall clock must stop,
// on the same content under the same allowance, before a refresh stops
// reading the file. One stop says the machine may have been busy; three in a
// row say the file is too slow to parse inside its allowance.
const ClockStopsBeforeSkip = 3

// ClockStop is what parse_clock_stops (migration 0047) holds for one file: the
// content the wall clock last stopped its parse on, the allowance the parse
// ran under, and how many parses in a row the clock stopped on that content.
type ClockStop struct {
	Path        string
	ContentHash string
	Limit       time.Duration
	Stops       int
}

// TooSlow reports whether a refresh leaves the file as the index holds it:
// the clock stopped ClockStopsBeforeSkip parses in a row on contentHash, and
// the allowance the file would be parsed under now is not above the one they
// failed under.
func (c ClockStop) TooSlow(contentHash string, allowance time.Duration) bool {
	return c.Stops >= ClockStopsBeforeSkip && c.ContentHash == contentHash && allowance <= c.Limit
}

// TooSlowDetail is the sentence the reports put before a skipped file's stored
// parse error: that refresh no longer reads it, and how to make it read it.
func (c ClockStop) TooSlowDetail() string {
	return fmt.Sprintf("skipped: parse too slow (the %s wall-clock allowance stopped %d parses in a row of this content); "+
		"refresh keeps what the index holds until the file changes, the parse limit is raised above %s, "+
		"or 'graphlume index --full' reads every file again", c.Limit, c.Stops, c.Limit)
}

// ClockStops reads every row of parse_clock_stops by path. An index without
// the table (older than 0047) has none.
func (r *Registry) ClockStops(ctx context.Context) (map[string]ClockStop, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT path, content_hash, limit_us, stops FROM parse_clock_stops`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, fmt.Errorf("registry: clock stops: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ClockStop{}
	for rows.Next() {
		var c ClockStop
		var us int64
		if err := rows.Scan(&c.Path, &c.ContentHash, &us, &c.Stops); err != nil {
			return nil, fmt.Errorf("registry: clock stops: %w", err)
		}
		c.Limit = time.Duration(us) * time.Microsecond
		out[c.Path] = c
	}
	return out, rows.Err()
}

// noteParseClock records what one parse of path said about the wall clock.
// limit is the allowance that stopped it, zero when the clock did not: then
// the file's row goes. A stop on the content and allowance (or a smaller one)
// already recorded adds one to the count; any other stop starts it at one.
func noteParseClock(ctx context.Context, tx execer, path, contentHash string, limit time.Duration) error {
	if limit <= 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM parse_clock_stops WHERE path = ?`, path); err != nil {
			return fmt.Errorf("registry: clear clock stop of %s: %w", path, err)
		}
		return nil
	}
	// In an UPDATE every right-hand side reads the row as it was.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO parse_clock_stops (path, content_hash, limit_us, stops) VALUES (?, ?, ?, 1)
		ON CONFLICT (path) DO UPDATE SET
		       stops = CASE WHEN content_hash = excluded.content_hash AND excluded.limit_us <= limit_us
		                    THEN stops + 1 ELSE 1 END,
		       content_hash = excluded.content_hash,
		       limit_us = excluded.limit_us`,
		path, contentHash, max(limit.Microseconds(), 1)); err != nil {
		return fmt.Errorf("registry: record clock stop of %s: %w", path, err)
	}
	return nil
}

// NoteParseClock records, in the file's transaction, whether the wall clock
// stopped the parse that produced it: limit is the allowance that stopped it,
// zero when the clock did not. See noteParseClock.
func (w *FileTx) NoteParseClock(ctx context.Context, path, contentHash string, limit time.Duration) error {
	return noteParseClock(ctx, w.tx, path, contentHash, limit)
}

// NoteParseClock is FileTx.NoteParseClock for a file the Writer writes. A file
// the clock did not stop and that has no row costs no statement: the paths
// with a row are read once, with the first call.
func (w *Writer) NoteParseClock(ctx context.Context, path, contentHash string, limit time.Duration) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	if w.clockStopped == nil {
		w.clockStopped = map[string]bool{}
		rows, err := w.tx.QueryContext(w.rowCtx, `SELECT path FROM parse_clock_stops`)
		if err != nil {
			return w.fail(fmt.Errorf("registry: clock stops: %w", err))
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				_ = rows.Close()
				return w.fail(fmt.Errorf("registry: clock stops: %w", err))
			}
			w.clockStopped[p] = true
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return w.fail(fmt.Errorf("registry: clock stops: %w", err))
		}
	}
	if limit <= 0 && !w.clockStopped[path] {
		return nil
	}
	if err := noteParseClock(w.rowCtx, w.tx, path, contentHash, limit); err != nil {
		return w.fail(err)
	}
	w.clockStopped[path] = limit > 0
	return nil
}
