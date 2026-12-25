package hookledger

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Sources of a telemetry event.
const (
	SourceReadSymbol   = "read_symbol"
	SourceSandboxQuery = "sandbox_query"
	// SourceRepeat is a shell result with the lines the agent already had
	// left out: Raw is what the command printed, Shown what was passed on. A
	// Raw of 0 is what was passed on again when the command was repeated.
	SourceRepeat = "repeat"
)

// Event is one repeated shell result, or one MCP answer that stands for something larger: a definition read
// by symbol (Raw is the most a Read of its file returns), or a part of a kept
// output (Raw is 0: the whole was counted when it was kept).
type Event struct {
	Time    time.Time
	Source  string
	PathKey string // PathKey of the file, "" when there is none
	Raw     int64
	Shown   int64
	// Wrapped marks a repeat in the output of a command that ran under 'hook
	// wrap': Raw is then what the wrapper printed, which its row has already.
	Wrapped bool
}

// AddEvent writes one event.
func (l *Ledger) AddEvent(ctx context.Context, e Event) error {
	if e.Source == SourceRepeat {
		_, err := l.db.ExecWrite(ctx, `INSERT INTO hook_repeats (ts, raw_bytes, shown_bytes, wrapped) VALUES (?, ?, ?, ?)`, e.Time.Unix(), max(e.Raw, 0), max(e.Shown, 0), bit(e.Wrapped))
		return err
	}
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

// NoteEvent is RecordEvent for the hook, which holds up a tool call: it waits
// for another process's write no longer than Record does, and drops the event.
func NoteEvent(ctx context.Context, root string, e Event) {
	l, err := Open(ctx, root)
	if err != nil {
		return
	}
	_ = errors.Join(l.AddEvent(ctx, e), l.Close())
}

// EventsSince returns the events at or after t, oldest first; none from a
// ledger an earlier build wrote.
func (l *Ledger) EventsSince(ctx context.Context, t time.Time) ([]Event, error) {
	out, err := l.eventsOf(ctx, `SELECT ts, source, path_hash, raw_bytes, shown_bytes, 0 FROM telemetry_events WHERE ts >= ? ORDER BY ts, id`, t)
	if err != nil {
		return nil, err
	}
	const repeated = `SELECT ts, '` + SourceRepeat + `', '', raw_bytes, shown_bytes, %s FROM hook_repeats WHERE ts >= ? ORDER BY ts, id`
	repeats, err := l.eventsOf(ctx, fmt.Sprintf(repeated, "wrapped"), t)
	if missingColumn(err) {
		repeats, err = l.eventsOf(ctx, fmt.Sprintf(repeated, "0"), t)
	}
	if err != nil {
		return nil, err
	}
	out = append(out, repeats...)
	slices.SortStableFunc(out, func(a, b Event) int { return a.Time.Compare(b.Time) })
	return out, nil
}

func (l *Ledger) eventsOf(ctx context.Context, query string, t time.Time) ([]Event, error) {
	rows, err := l.db.QueryContext(ctx, query, t.Unix())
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
		if err := rows.Scan(&ts, &e.Source, &e.PathKey, &e.Raw, &e.Shown, &e.Wrapped); err != nil {
			return nil, err
		}
		e.Time = time.Unix(ts, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
