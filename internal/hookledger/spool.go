package hookledger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/store"
)

// The spool is how `graphlume hook pre-tool` records a decision without
// opening SQLite. Claude Code starts that process before every tool call and
// waits for it to exit, and opening hooks.db, writing one row and closing it
// (which checkpoints the write-ahead log) cost more than the decision itself:
// 25 ms on an idle machine and 80 ms and more on a busy one, on every Bash,
// Read and Grep call, a passthrough included.
//
// Spool appends the row as one JSON line to .graphlume/hooks.spool. Open
// moves every spooled row into hooks.db before it returns, and OpenReadOnly
// does the same first, so whoever reads the ledger (the hook's own session
// questions, gain, discover, doctor) sees the rows in the order they were
// written, and rows written straight to hooks.db by a later process land
// after the spooled ones.
//
// The spool is its own lock: an append and the move each open it once and
// hold an exclusive lock on it while they write, so a row is never written
// into a spool that is being emptied, and an append costs one file open. The
// move applies the rows and then empties the spool: a process that dies in
// between leaves rows that are applied again, never rows that are lost.
const (
	spoolName = "hooks.spool"
	// spoolWait is how long an append waits for a move to let go of the lock
	// before the row is dropped, as a row that cannot be written always was.
	spoolWait = 20 * time.Millisecond
	// maxSpoolBytes stops an append to a spool nothing has emptied: 4 MiB is
	// some twenty thousand decisions.
	maxSpoolBytes = 4 << 20
	// maxSpoolLine bounds one line read back.
	maxSpoolLine = 64 << 10
	// drainBatch is how many spooled rows one transaction moves. A move that
	// runs out of time keeps the batches before it.
	drainBatch = 500
)

// SpoolPath is where the spool of the project at root lives.
func SpoolPath(root string) string { return filepath.Join(root, ".graphlume", spoolName) }

// spooledRow is a Row as one line of the spool.
type spooledRow struct {
	Session     string `json:"s,omitempty"`
	TS          int64  `json:"t"`
	Tool        string `json:"tool,omitempty"`
	Hash        string `json:"h,omitempty"`
	Route       string `json:"r,omitempty"`
	Raw         int64  `json:"raw,omitempty"`
	Compressed  int64  `json:"c,omitempty"`
	ExitCode    *int   `json:"x,omitempty"`
	TeePath     string `json:"tee,omitempty"`
	Rewritten   bool   `json:"rw,omitempty"`
	WriteDenied bool   `json:"wd,omitempty"`
	Search      bool   `json:"q,omitempty"`
}

// spoolSafe refuses a spool that is not a regular file, as safe refuses such
// a ledger: a checkout can hold a link, and the spool is written.
func spoolSafe(root string) error {
	if err := safe(root); err != nil {
		return err
	}
	if fi, err := os.Lstat(SpoolPath(root)); err == nil && !fi.Mode().IsRegular() {
		return errors.New(SpoolPath(root) + " is not a regular file")
	}
	return nil
}

// lockSpool opens the spool, creating it, and locks it, waiting up to wait
// for another holder. The lock's File is the spool.
func lockSpool(root string, wait time.Duration) (*lockfile.Lock, error) {
	deadline := time.Now().Add(wait)
	for {
		l, err := lockfile.TryLock(SpoolPath(root))
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, lockfile.ErrLocked) || !time.Now().Before(deadline) {
			return nil, err
		}
		time.Sleep(time.Millisecond)
	}
}

// Spool appends r to the project's spool and reports whether it was kept. It
// opens no database. Like Record it is best effort: without a .graphlume
// directory, with the lock held too long or on any other failure the row is
// dropped.
func Spool(root string, r Row) bool { return SpoolWithin(root, r, spoolWait) }

// SpoolWithin is Spool, waiting up to wait for a move to let go of the lock. A
// command that has run and been answered can wait longer than a decision that
// holds up a call.
func SpoolWithin(root string, r Row, wait time.Duration) bool {
	if fi, err := os.Lstat(filepath.Dir(SpoolPath(root))); err != nil || !fi.IsDir() {
		return false
	}
	if spoolSafe(root) != nil {
		return false
	}
	line, err := json.Marshal(spooledRow{
		Session: r.Session, TS: r.Time.Unix(), Tool: r.Tool, Hash: r.Hash, Route: r.Route,
		Raw: r.Raw, Compressed: r.Compressed, ExitCode: r.ExitCode, TeePath: r.TeePath,
		Rewritten: r.Rewritten, WriteDenied: r.WriteDenied, Search: r.Search,
	})
	if err != nil || len(line) >= maxSpoolLine {
		return false
	}
	lock, err := lockSpool(root, wait)
	if err != nil {
		return false
	}
	f := lock.File()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil || end > maxSpoolBytes {
		_ = lock.Unlock()
		return false
	}
	_, werr := f.Write(append(line, '\n'))
	return lock.Unlock() == nil && werr == nil
}

// spoolPending reports whether the spool holds a row, without taking its lock.
func spoolPending(root string) bool {
	fi, err := os.Lstat(SpoolPath(root))
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

// SpoolFilling reports a spool that has gone long without a reader, and that
// somebody should open the ledger to empty before it takes no more.
func SpoolFilling(root string) bool {
	fi, err := os.Lstat(SpoolPath(root))
	return err == nil && fi.Size() > maxSpoolBytes/8
}

// drain moves the spooled rows into the ledger, oldest first, and empties
// the spool. Best effort: a spool that cannot be locked or read is left for
// the next open, and a line that is not a row is skipped.
func (l *Ledger) drain(ctx context.Context, root string) {
	if !spoolPending(root) || spoolSafe(root) != nil {
		return
	}
	lock, err := lockSpool(root, spoolWait)
	if err != nil {
		return
	}
	defer func() { _ = lock.Unlock() }()
	f := lock.File()
	b, err := io.ReadAll(io.LimitReader(f, maxSpoolBytes+maxSpoolLine))
	if err != nil || len(b) == 0 {
		return
	}
	// rest is what has not been moved.
	rest := b
	for len(rest) > 0 {
		after := rest
		if err := l.inTx(ctx, func(l *Ledger) error {
			var err error
			after, err = l.applySpooled(ctx, rest)
			return err
		}); err != nil {
			// The ledger takes no write now (another process holds it, or
			// time is up): this batch and those after it stay spooled for
			// the next open.
			break
		}
		rest = after
	}
	if len(rest) == len(b) {
		return
	}
	_ = f.Truncate(0)
	if len(rest) > 0 {
		_, _ = f.WriteAt(rest, 0)
	}
}

// applySpooled writes the rows of b's first drainBatch lines and returns the
// rest of b. A line that is not a row, and a row the ledger refuses, are
// passed over, as Record drops one.
func (l *Ledger) applySpooled(ctx context.Context, b []byte) (rest []byte, err error) {
	for n := 0; len(b) > 0 && n < drainBatch; n++ {
		line, after, _ := bytes.Cut(b, []byte{'\n'})
		b = after
		var s spooledRow
		if json.Unmarshal(line, &s) != nil {
			continue
		}
		err := l.apply(ctx, Row{
			Session: s.Session, Time: time.Unix(s.TS, 0), Tool: s.Tool, Hash: s.Hash, Route: s.Route,
			Raw: s.Raw, Compressed: s.Compressed, ExitCode: s.ExitCode, TeePath: s.TeePath,
			Rewritten: s.Rewritten, WriteDenied: s.WriteDenied, Search: s.Search,
		})
		if err != nil && (ctx.Err() != nil || store.IsBusy(err)) {
			return nil, err
		}
	}
	return b, nil
}
