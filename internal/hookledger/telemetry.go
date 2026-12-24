package hookledger

import (
	"context"
	"errors"
	"time"
)

// Sources of a telemetry event.
const (
	SourceReadSymbol   = "read_symbol"
	SourceSandboxQuery = "sandbox_query"
)

// Event is one MCP answer that stands for something larger: a definition read
// by symbol (Raw is the most a Read of its file returns), or a part of a kept
// output (Raw is 0: the whole was counted when it was kept).
type Event struct {
	Time    time.Time
	Source  string
	PathKey string // PathKey of the file, "" when there is none
	Raw     int64
	Shown   int64
}

// AddEvent writes one event.
func (l *Ledger) AddEvent(ctx context.Context, e Event) error {
	_, err := l.db.ExecWrite(ctx, `INSERT INTO telemetry_events (ts, source, path_hash, raw_bytes, shown_bytes) VALUES (?, ?, ?, ?, ?)`,
		e.Time.Unix(), e.Source, e.PathKey, max(e.Raw, 0), max(e.Shown, 0))
	return err
}

// eventBusy is how long an event waits for another process's write. A server
// can wait where the hook, which holds up a tool call, cannot; a write takes a
// few milliseconds, so agents that write at once all get their turn.
const eventBusy = 5 * time.Second

// RecordEvent writes one event. The caller may ignore the error: an event is
// bookkeeping.
func RecordEvent(ctx context.Context, root string, e Event) error {
	l, err := openWait(ctx, root, eventBusy)
	if err != nil {
		return err
	}
	return errors.Join(l.AddEvent(ctx, e), l.Close())
}

// EventsSince returns the events at or after t, oldest first; none from a
// ledger an earlier build wrote.
func (l *Ledger) EventsSince(ctx context.Context, t time.Time) ([]Event, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT ts, source, path_hash, raw_bytes, shown_bytes FROM telemetry_events WHERE ts >= ? ORDER BY ts, id`, t.Unix())
	if err != nil {
		if missingTable(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var ts int64
		if err := rows.Scan(&ts, &e.Source, &e.PathKey, &e.Raw, &e.Shown); err != nil {
			return nil, err
		}
		e.Time = time.Unix(ts, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
