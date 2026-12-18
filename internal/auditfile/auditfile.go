// Package auditfile writes the audit log so that several processes can share
// one file and the file can be rotated without losing or splitting a line.
//
// Every agent runs its own `graphlume serve`, and `graphlume tool call` is a
// process per call, so one project's .graphlume/audit.jsonl has as many
// writers as there are agents. A writer that kept the file open and rotated it
// by itself would rename the file out from under the others, which would go
// on appending to the renamed copy, and two of them deciding to rotate at once
// would rotate twice.
//
// So no writer keeps the file open. Each line is written under an exclusive
// lock on a file beside the log (audit.lock for audit.jsonl: flock on Unix,
// LockFileEx on Windows, both released by the system if the holder dies):
// open the log, check its size, rotate it if this line would take it past the
// limit, write the line, close. Every writer sees the rotation the moment it
// happens, and so does an external tool's rename (logrotate's default).
//
// The lock is waited for at most LockWait (500 ms by default). A line that
// cannot get it in that time is dropped and counted (Dropped) rather than
// holding up the tool call it records: a slow disk must not become an outage.
package auditfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	acqfs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/safefile"
)

// DefaultLockWait is how long a line waits for the lock before it is dropped.
const DefaultLockWait = 500 * time.Millisecond

// lockPollMax caps the pause between attempts to take a busy lock. The lock is
// held for one open, write and close, so a short pause finds it free; the cap
// keeps a waiter from sleeping through most of LockWait.
const lockPollMax = 10 * time.Millisecond

// backupStamp is the rotation time in a backup's name: UTC, fixed width, so
// backups sort by name in the order they were rotated.
const backupStamp = "20060102T150405.000000000Z"

// MinComplianceRetention is the shortest MaxAge a compliance log accepts.
const MinComplianceRetention = 365 * 24 * time.Hour

// ErrLockTimeout is returned by Write for a line dropped because another
// process held the lock for longer than LockWait.
var ErrLockTimeout = errors.New("audit log: the lock was busy; the line was dropped")

// Options bound the log.
type Options struct {
	// MaxBytes rotates the log before a line that would take it past this
	// size. A line longer than MaxBytes still gets a file of its own. Zero
	// never rotates.
	MaxBytes int64
	// MaxBackups is how many rotated files are kept; the oldest go first.
	// Zero keeps them all.
	MaxBackups int
	// MaxAge removes rotated files rotated longer ago than this. Zero keeps
	// them however old.
	MaxAge time.Duration
	// LockWait is how long a line waits for the lock. Zero means
	// DefaultLockWait.
	LockWait time.Duration
	// Chain links every JSON line to the one before it and seals each file
	// at rotation (see chain.go), so Verify can tell an edited, removed or
	// missing piece of the log.
	Chain bool
	// ChainKey signs the seals. Empty leaves them unsigned.
	ChainKey []byte
	// Sinks receive every line after it was written to the log (syslog,
	// OTLP, a JSON-lines file; see export_syslog.go, export_otlp.go and
	// export_file.go), with secrets in its values redacted. The log file
	// stays the record: a sink that cannot deliver drops the line.
	Sinks []Sink
	// Compliance is the regulated mode: MaxAge below MinComplianceRetention
	// is refused by Open, and the server answers 503 while Ready reports the
	// log cannot be written, rather than answering without a record.
	Compliance bool

	// now is the clock, for tests. Nil means time.Now.
	now func() time.Time
}

// Writer appends lines to the log at a path. Each Write must be one whole
// line: it is the unit that is locked, rotated around and dropped.
//
// Safe for concurrent use, and for use by several processes at once.
type Writer struct {
	mu       sync.Mutex
	path     string
	lockPath string
	opts     Options
	dropped  atomic.Uint64
	failedAt atomic.Int64 // unix nanos of the last failed write; 0 after a write succeeded
	recorded uint64       // drops already added to the .dropped file; guarded by mu
}

// Open returns a writer for the log at path, creating its directory and the
// file (mode 0600) when they do not exist, so a path that cannot be written is
// reported now rather than lost one line at a time. Rotated files past the
// limits are removed.
func Open(path string, opts Options) (*Writer, error) {
	if opts.Compliance && opts.MaxAge > 0 && opts.MaxAge < MinComplianceRetention {
		return nil, fmt.Errorf("audit log: compliance keeps rotated files at least 365 days; a retention of %s is refused", opts.MaxAge)
	}
	if opts.LockWait <= 0 {
		opts.LockWait = DefaultLockWait
	}
	if opts.now == nil {
		opts.now = time.Now
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create audit log directory: %w", err)
		}
	}
	f, err := openLog(path)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("open audit log %s: %w", path, err)
	}
	w := &Writer{path: path, lockPath: LockPath(path), opts: opts}
	lock, err := w.lock()
	if err != nil && !errors.Is(err, ErrLockTimeout) {
		return nil, err
	}
	if lock != nil {
		w.prune()
		_ = lock.Unlock()
	}
	return w, nil
}

// LockPath is the lock file of the log at path: its name with the extension
// replaced by .lock, so .graphlume/audit.jsonl is locked by
// .graphlume/audit.lock.
func LockPath(path string) string {
	stem, _ := splitName(path)
	lock := filepath.Join(filepath.Dir(path), stem+".lock")
	if lock == filepath.Clean(path) {
		return path + ".lock"
	}
	return lock
}

// Write appends p, which must be one whole line. On a lock that stays busy
// for LockWait it writes nothing, counts the line in Dropped and returns
// ErrLockTimeout.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	lock, err := w.lock()
	if err != nil {
		w.dropped.Add(1)
		return 0, err
	}
	defer func() { _ = lock.Unlock() }()
	w.recordDropped()
	n, err := w.writeLocked(p)
	w.noteWrite(err)
	if err == nil {
		w.emit(p)
	}
	return n, err
}

// Ready reports whether the log can take a line now: nil when it opens for
// appending and no write failed in the last few seconds. A compliance server
// answers 503 while it is not nil. It writes nothing and does not take the lock.
func (w *Writer) Ready() error {
	f, err := openLog(w.path)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("audit log %s: %w", w.path, err)
	}
	if at := w.failedAt.Load(); at != 0 && w.opts.now().Sub(time.Unix(0, at)) < failedHold {
		return fmt.Errorf("audit log %s: a write failed %s ago", w.path, w.opts.now().Sub(time.Unix(0, at)).Round(time.Millisecond))
	}
	return nil
}

// failedHold is how long a failed write keeps Ready failing even when the log
// opens again (a full disk opens fine and fails on write); after it the next
// request probes afresh.
const failedHold = 5 * time.Second

func (w *Writer) noteWrite(err error) {
	if err != nil {
		w.failedAt.Store(w.opts.now().UnixNano())
	} else {
		w.failedAt.Store(0)
	}
}

// emit hands written lines to the sinks, their secrets redacted first: an
// export leaves this machine or lands where other tools read it.
func (w *Writer) emit(p []byte) {
	if len(w.opts.Sinks) == 0 {
		return
	}
	p = redactLines(p)
	for _, s := range w.opts.Sinks {
		s.Emit(p)
	}
}

// WriteBatch appends p, which holds one or more whole lines, under one lock
// acquisition. Rotation is checked once, before the batch, so a batch may take
// the log past MaxBytes by its own length (the Batcher caps it at 256 KiB). If
// the log ends in a line that was never finished (a writer died mid-write),
// a newline is written first so the batch's first line is not glued to it.
// On a lock that stays busy, or a failed write, nothing of the batch is
// counted as written: every line in it is added to Dropped.
func (w *Writer) WriteBatch(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	lines := uint64(max(0, bytes.Count(p, []byte("\n"))))
	if p[len(p)-1] != '\n' {
		lines++
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	lock, err := w.lock()
	if err != nil {
		w.dropped.Add(lines)
		return 0, err
	}
	defer func() { _ = lock.Unlock() }()
	w.recordDropped()
	if tornTail(w.path) {
		p = append([]byte{'\n'}, p...)
	}
	n, err := w.writeLocked(p)
	w.noteWrite(err)
	if err != nil {
		w.dropped.Add(lines)
	} else {
		w.emit(p)
	}
	return n, err
}

// tornTail reports whether the log is non-empty and does not end in a newline.
func tornTail(path string) bool {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return false
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], fi.Size()-1); err != nil {
		return false
	}
	return b[0] != '\n'
}

// Dropped is how many lines this writer did not write because it could not
// take the lock.
func (w *Writer) Dropped() uint64 { return w.dropped.Load() }

// DroppedPath is the file that counts lines dropped by every writer of the
// log at path: <stem>.dropped beside it.
func DroppedPath(path string) string {
	stem, _ := splitName(path)
	return filepath.Join(filepath.Dir(path), stem+".dropped")
}

// ReadDropped is the count in DroppedPath(path); zero when there is none.
func ReadDropped(path string) (uint64, error) {
	b, err := os.ReadFile(DroppedPath(path))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
}

// recordDropped adds this writer's unrecorded drops to the shared count. The
// caller holds the log's lock.
func (w *Writer) recordDropped() {
	n := w.dropped.Load() - w.recorded
	if n == 0 {
		return
	}
	have, _ := ReadDropped(w.path)
	tmp := DroppedPath(w.path) + ".tmp"
	if os.WriteFile(tmp, []byte(strconv.FormatUint(have+n, 10)+"\n"), 0o600) == nil &&
		os.Rename(tmp, DroppedPath(w.path)) == nil {
		w.recorded += n
	}
}

// Flush records any drops not yet counted, waiting for the lock as Write
// does. Call it before closing.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dropped.Load() == w.recorded {
		return nil
	}
	lock, err := w.lock()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	w.recordDropped()
	return nil
}

// lock takes the lock within LockWait. Another process holding it for the
// whole time is ErrLockTimeout; anything else is the error that stopped it.
func (w *Writer) lock() (*acqfs.FileLock, error) {
	deadline := time.Now().Add(w.opts.LockWait)
	pause := time.Millisecond
	for {
		l, err := acqfs.TryLock(w.lockPath)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, acqfs.ErrLocked) {
			return nil, fmt.Errorf("audit log lock: %w", err)
		}
		left := time.Until(deadline)
		if left <= 0 {
			return nil, ErrLockTimeout
		}
		time.Sleep(min(pause, left))
		pause = min(2*pause, lockPollMax)
	}
}

// writeLocked is open, check the size, rotate if needed, write, close. The
// caller holds the lock.
func (w *Writer) writeLocked(p []byte) (int, error) {
	f, err := openLog(w.path)
	if err != nil {
		return 0, err
	}
	out := p
	if w.opts.Chain {
		if out, err = w.chained(p); err != nil {
			_ = f.Close()
			return 0, err
		}
	}
	if w.opts.MaxBytes > 0 {
		if fi, err := f.Stat(); err == nil && fi.Size() > 0 && fi.Size()+int64(len(out)) > w.opts.MaxBytes {
			_ = f.Close()
			// A rotation that fails (a reader on Windows holding the file
			// open refuses the rename) leaves the line to go to the current
			// file: an oversized log is better than a lost record. A seal
			// written before a failed rename stays in the file, and the
			// chain goes on through it.
			sealed := !w.opts.Chain || w.seal() == nil
			if sealed && w.rotate() == nil {
				w.prune()
			}
			if f, err = openLog(w.path); err != nil {
				return 0, err
			}
			if w.opts.Chain {
				if out, err = w.chained(p); err != nil {
					_ = f.Close()
					return 0, err
				}
			}
		}
	}
	n, werr := f.Write(out)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		return min(n, len(p)), fmt.Errorf("write audit log %s: %w", w.path, err)
	}
	if w.opts.Chain {
		if last, ok := lastLineHash(out); ok {
			if err := w.writeHead(last); err != nil {
				return len(p), fmt.Errorf("write audit log head %s: %w", w.path, err)
			}
		}
	}
	return len(p), nil
}

// chained is p linked into the chain at the log's current end. A log that
// ends in a line a writer never finished gets a newline first, so the first
// new line is not glued to it. The caller holds the lock.
func (w *Writer) chained(p []byte) ([]byte, error) {
	link, err := w.chainHead()
	if err != nil {
		return nil, fmt.Errorf("audit log chain %s: %w", w.path, err)
	}
	out := chainLines(p, link)
	if len(p) > 0 && p[0] != '\n' && tornTail(w.path) {
		out = append([]byte{'\n'}, out...)
	}
	return out, nil
}

// rotate renames the log to a backup named for the rotation time. The next
// write creates the log anew.
func (w *Writer) rotate() error {
	stem, ext := splitName(w.path)
	dir := filepath.Dir(w.path)
	at := w.opts.now().UTC()
	for {
		name := filepath.Join(dir, stem+"-"+at.Format(backupStamp)+ext)
		if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return os.Rename(w.path, name)
		}
		// Two rotations within the clock's resolution: the later one takes
		// the next free instant, so names still sort in rotation order.
		at = at.Add(time.Nanosecond)
	}
}

// backup is one rotated file.
type backup struct {
	path string
	at   time.Time
}

// backups are the rotated files of the log, oldest first. Only names this
// package writes are listed: another file in the directory is never touched.
func (w *Writer) backups() []backup {
	stem, ext := splitName(w.path)
	dir := filepath.Dir(w.path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	prefix := stem + "-"
	var out []backup
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ext) {
			continue
		}
		stamp := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ext)
		at, err := time.Parse(backupStamp, stamp)
		if err != nil {
			continue
		}
		out = append(out, backup{path: filepath.Join(dir, name), at: at})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// prune removes the rotated files past MaxAge and then the oldest past
// MaxBackups. The caller holds the lock.
func (w *Writer) prune() {
	if w.opts.MaxAge <= 0 && w.opts.MaxBackups <= 0 {
		return
	}
	all := w.backups()
	keep := all[:0]
	cutoff := w.opts.now().Add(-w.opts.MaxAge)
	for _, b := range all {
		if w.opts.MaxAge > 0 && b.at.Before(cutoff) {
			_ = os.Remove(b.path)
			continue
		}
		keep = append(keep, b)
	}
	if w.opts.MaxBackups > 0 {
		for len(keep) > w.opts.MaxBackups {
			_ = os.Remove(keep[0].path)
			keep = keep[1:]
		}
	}
}

// splitName is the log's file name without and with only its extension:
// audit and .jsonl for .graphlume/audit.jsonl.
func splitName(path string) (stem, ext string) {
	base := filepath.Base(path)
	ext = filepath.Ext(base)
	return strings.TrimSuffix(base, ext), ext
}

// openLog opens the log for appending, readable only by the user: it records
// which tools were asked about what, which is a map of what someone is
// working on.
func openLog(path string) (*os.File, error) {
	f, err := safefile.OpenNoFollow(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open audit log %s: %w", path, err)
	}
	return f, nil
}
