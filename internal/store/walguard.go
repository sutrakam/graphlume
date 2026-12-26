package store

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// WALGuardThresholdBytes is the -wal size at which the guard runs a RESTART
// checkpoint: a quarter of JournalSizeLimitBytes, so the log is reset well before
// the 2*JournalSizeLimitBytes bound the soak test asserts.
const WALGuardThresholdBytes = JournalSizeLimitBytes / 4

// walWriterLimitBytes is the -wal size at which BeginWrite runs the guard's
// RESTART itself before it begins. The guard goroutine normally resets the log
// near WALGuardThresholdBytes; this is the backstop for when it cannot keep up
// (its tick slips on a loaded machine, or it is backing off after readers
// defeated a RESTART), so the bound holds without depending on scheduling.
// It is the hard ceiling (64 MiB plus one commit); the guard's own threshold
// above is the steady state (about 17 MiB while the guard runs). A log seen at
// 57-67 MiB means the guard was not running, not that the design allows it.
const walWriterLimitBytes = JournalSizeLimitBytes

const (
	// walGuardInterval is how often the guard looks at the -wal size. It
	// stays short: TestWALStaysBoundedUnderReaders measured the log peaking
	// at about 17 MB with 5 ms and at 265-650 MB with 100 ms under four
	// back-to-back readers, because a slower guard lets each reader gap the
	// RESTART needs go by unseen. The tick is only an os.Stat of the -wal file
	// (200 a second); a checkpoint is never retried on the tick, only after a
	// RESTART readers defeated, and then on walGuardBackoff and longer.
	walGuardInterval = 5 * time.Millisecond
	// walGuardIdleInterval is how often it looks at a log that nothing
	// writes: 200 looks a second kept 2% of a core busy in a watch that had
	// nothing to do. A write by this process ends the pause at once
	// (beforeWrite), and one by another process is seen within it; that
	// process has a guard of its own.
	walGuardIdleInterval = 250 * time.Millisecond
	// walGuardQuiet is how long a log is left alone before the guard slows
	// down: longer than the gaps between the commits of one index run.
	walGuardQuiet = time.Second
	// walGuardBusy is how long one RESTART waits for readers to leave the log.
	walGuardBusy = 2 * time.Second
	// walGuardBackoff is the pause after a RESTART that readers defeated. It
	// doubles with each defeat in a row, up to walGuardMaxBackoff: a RESTART
	// holds the write lock while it waits, so under readers that never leave
	// a gap a fixed pause would stall writers for two seconds of every three.
	walGuardBackoff    = time.Second
	walGuardMaxBackoff = 30 * time.Second
)

// idleCheckpointAfter is how long a repo goes without a write (the -wal file's
// modification time) before the guard truncates the log. A var so a test can
// shorten it.
var idleCheckpointAfter = 30 * time.Second

// walGuardPause is the pause after the defeats-th RESTART in a row that
// readers defeated.
func walGuardPause(defeats int) time.Duration {
	d := walGuardBackoff
	for i := 1; i < defeats && d < walGuardMaxBackoff; i++ {
		d *= 2
	}
	return min(d, walGuardMaxBackoff)
}

// walGuard keeps the -wal file bounded when short readers run back to back.
//
// Root cause it answers: SQLite restarts the log (writes from frame 1 again)
// only when a checkpoint has copied every frame AND no reader still holds a
// read mark into the log. The automatic checkpoint is PASSIVE: it copies up to
// the oldest reader's mark and never waits, so with several readers
// overlapping, some reader always sits on an older frame, the log never
// restarts and every commit appends (236 MB under -race, 3.7 GB without, in
// 20 s). Nothing was holding a connection or a transaction open; the readers
// were short, they only never left a gap.
//
// The guard watches the file and, past WALGuardThresholdBytes, runs
// wal_checkpoint(RESTART) on the writer connection. RESTART holds the write
// lock, so no new frames arrive, and waits (busy handler) for the readers
// that started earlier to finish; readers starting meanwhile see a fully
// copied log and do not pin it. It does nothing while the caller has turned
// automatic checkpoints off on purpose (SetWriterAutocheckpoint(0)).
type walGuard struct {
	db   *DB
	quit chan struct{}
	done chan struct{}
	once sync.Once
	// mu serialises the guard's checkpoint with checkpointWAL, so a caller's
	// TRUNCATE (short busy wait) is not turned away by the guard's own RESTART.
	mu sync.Mutex
	// defeats counts the checkpoints in a row that readers defeated, the
	// guard's and BeginWrite's backstop's alike, and sets how long the next
	// waits (walGuardPause): a checkpoint holds the write lock for
	// walGuardBusy while it waits, whoever runs it. guardUntil and
	// backstopUntil (Unix nanoseconds) are when each may try again. A
	// backstop defeat holds both off; a guard defeat holds off only the
	// guard. The backstop is the hard ceiling for when the guard is backing
	// off: with the guard's hold-off silencing it too, four short readers
	// that defeated one guard RESTART let every commit append for up to
	// walGuardMaxBackoff (the soak's log peaked at 108-143 MB, over its
	// 68 MiB bound). Short readers rarely defeat the backstop's own
	// two-second wait; a reader that holds its snapshot does, and then the
	// backstop holds off on the shared count.
	defeats       atomic.Int64
	guardUntil    atomic.Int64
	backstopUntil atomic.Int64
	// asleep is set while the guard waits walGuardIdleInterval, and wake ends
	// that wait.
	asleep atomic.Bool
	wake   chan struct{}
	// looks counts the times the guard looked at the log.
	looks atomic.Int64
	// checkpoints counts the checkpoints the guard and the backstop ran.
	checkpoints atomic.Int64
}

// note records how one of the guard's checkpoints ended: a defeat holds the
// guard's next one off for walGuardPause; a success, the log reset, clears
// every hold-off.
func (g *walGuard) note(ok bool) {
	if ok {
		g.defeats.Store(0)
		g.guardUntil.Store(0)
		g.backstopUntil.Store(0)
		return
	}
	g.guardUntil.Store(g.pauseEnd())
}

// noteBackstop is note for the backstop's checkpoint: a defeat holds both off.
func (g *walGuard) noteBackstop(ok bool) {
	if !ok {
		end := g.pauseEnd()
		g.backstopUntil.Store(end)
		g.guardUntil.Store(end)
		return
	}
	g.note(true)
}

func (g *walGuard) pauseEnd() int64 {
	return time.Now().Add(walGuardPause(int(g.defeats.Add(1)))).UnixNano()
}

func (g *walGuard) heldOff() bool { return time.Now().UnixNano() < g.guardUntil.Load() }

func (g *walGuard) backstopHeldOff() bool {
	return time.Now().UnixNano() < g.backstopUntil.Load()
}

// startWALGuard sets d.guard and then starts it. The guard's goroutine reads
// d.guard (checkpointWAL serialises on it), so the field is written before the
// goroutine exists rather than by the caller after it has started.
func startWALGuard(d *DB) {
	g := &walGuard{db: d, quit: make(chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	d.guard = g
	go g.run()
}

// stop ends the guard and waits for it; safe on nil and when repeated.
func (g *walGuard) stop() {
	if g == nil {
		return
	}
	g.once.Do(func() { close(g.quit) })
	<-g.done
}

func (g *walGuard) run() {
	defer close(g.done)
	t := time.NewTimer(walGuardInterval)
	defer t.Stop()
	var size int64
	var mod, changed time.Time
	for {
		select {
		case <-g.quit:
			return
		case <-t.C:
		case <-g.wake:
			changed = time.Now()
		}
		g.looks.Add(1)
		fi, err := os.Stat(g.db.path + "-wal")
		if err == nil {
			if fi.Size() != size || !fi.ModTime().Equal(mod) {
				size, mod, changed = fi.Size(), fi.ModTime(), time.Now()
			}
			g.look(fi)
		}
		// Slow down only for a log that is small and still: an oversized one
		// is waiting for a gap between readers, which only a short tick sees.
		idle := time.Since(changed) >= walGuardQuiet && (err != nil || size < WALGuardThresholdBytes)
		g.asleep.Store(idle)
		if idle {
			t.Reset(walGuardIdleInterval)
		} else {
			t.Reset(walGuardInterval)
		}
	}
}

// look checkpoints the log fi describes if it is due.
func (g *walGuard) look(fi os.FileInfo) {
	// An open write pass holds the write transaction the checkpoint
	// would need; the pass's own end checkpoints (CheckpointPassive).
	if g.db.autocheckpointOff.Load() || (g.db.hub != nil && g.db.hub.current() != nil) {
		return
	}
	if fi.Size() < WALGuardThresholdBytes {
		// Idle: no write for idleCheckpointAfter and a log left behind.
		// A TRUNCATE that readers turn away leaves the checkpoint
		// pending: it is retried on the same backoff, so an oversized
		// log (past JournalSizeLimitBytes) is not forgotten.
		if fi.Size() == 0 || time.Since(fi.ModTime()) < idleCheckpointAfter {
			g.note(true)
			return
		}
		if !g.heldOff() {
			g.note(g.idleTruncate())
		}
		return
	}
	if !g.heldOff() {
		g.restart()
	}
}

// writing ends the guard's idle pause: this process is about to write.
func (g *walGuard) writing() {
	if g.asleep.Load() {
		select {
		case g.wake <- struct{}{}:
		default:
		}
	}
}

// idleTruncate runs wal_checkpoint(TRUNCATE) once; false when readers turned it
// away (only a passive checkpoint ran), so the caller keeps it pending.
func (g *walGuard) idleTruncate() bool {
	ctx, cancel := context.WithTimeout(context.Background(), walGuardBusy)
	defer cancel()
	res, err := checkpointWAL(ctx, g.db)
	return err != nil || res == "truncate"
}

// restart runs one checkpoint that resets the log; false when readers
// defeated it.
func (g *walGuard) restart() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	ok := g.restartLocked()
	g.note(ok)
	return ok
}

// beforeWrite is BeginWrite's backstop: past walWriterLimitBytes it runs one
// RESTART on the caller's goroutine, so commits cannot outrun a guard that
// fell behind. Skipped while the guard is told to hold off (autocheckpoint
// off, an open write pass) or its lock is held (a compaction or a caller's
// checkpoint is already resetting the log). A RESTART that readers defeat
// still lets the write go ahead; it only cost the writer the busy wait.
//
// That wait is walGuardBusy, and a reader that holds its snapshot (a long
// query, an open cursor) defeats every RESTART for as long as it lives, so
// after a defeat of its own the backstop holds off (walGuardPause):
// without that, every write past the limit waited two seconds for a
// checkpoint that could not succeed (30 writes, 61 s).
func (g *walGuard) beforeWrite() {
	if g == nil {
		return
	}
	g.writing()
	if g.db.autocheckpointOff.Load() || (g.db.hub != nil && g.db.hub.current() != nil) {
		return
	}
	if fi, err := os.Stat(g.db.path + "-wal"); err != nil || fi.Size() < walWriterLimitBytes {
		return
	}
	if g.backstopHeldOff() || !g.mu.TryLock() {
		return
	}
	defer g.mu.Unlock()
	if g.backstopHeldOff() {
		return
	}
	g.noteBackstop(g.restartLocked())
}

// restartLocked checkpoints the whole log and truncates the file.
//
// TRUNCATE, not RESTART: both wait for the same thing (every frame copied
// and no reader left in the log), but RESTART leaves the file the size it
// was, and the guard judges the log by the size of its file. A log that had
// once reached the threshold (one transaction of 16 MiB does it, with no
// reader involved) therefore read as over it from then on, and the guard
// took the write lock and checkpointed on every tick, 200 times a second,
// until the index had been idle for idleCheckpointAfter: 60 to 83
// checkpoints during 50 small writes, measured.
func (g *walGuard) restartLocked() bool {
	g.checkpoints.Add(1)
	ctx, cancel := context.WithTimeout(context.Background(), walGuardBusy+5*time.Second)
	defer cancel()
	conn, err := g.db.Writer().Conn(ctx)
	if err != nil {
		return true
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", walGuardBusy.Milliseconds())); err != nil {
		return true
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("PRAGMA busy_timeout = %d", g.db.busyMillis))
	}()
	var busy, logPages, done int
	err = conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &done)
	return err == nil && busy == 0
}

// exclusive blocks the guard's checkpoints until the returned func is called;
// a no-op on a store without a guard.
func (g *walGuard) exclusive() func() {
	if g == nil {
		return func() {}
	}
	g.mu.Lock()
	return g.mu.Unlock
}
