package store

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

// WALGuardThresholdBytes is the -wal size at which the guard runs a RESTART
// checkpoint: a quarter of JournalSizeLimitBytes, so the log is reset well before
// the 2*JournalSizeLimitBytes bound the soak test asserts.
const WALGuardThresholdBytes = JournalSizeLimitBytes / 4

const (
	// walGuardInterval is how often the guard looks at the -wal size. It
	// stays short: TestWALStaysBoundedUnderReaders measured the log peaking
	// at about 17 MB with 5 ms and at 265-650 MB with 100 ms under four
	// back-to-back readers, because a slower guard lets each reader gap the
	// RESTART needs go by unseen. A stat every 5 ms is cheap next to that.
	walGuardInterval = 5 * time.Millisecond
	// walGuardBusy is how long one RESTART waits for readers to leave the log.
	walGuardBusy = 2 * time.Second
	// walGuardBackoff is the pause after a RESTART that readers defeated. It
	// doubles with each defeat in a row, up to walGuardMaxBackoff: a RESTART
	// holds the write lock while it waits, so under readers that never leave
	// a gap a fixed pause would stall writers for two seconds of every three.
	walGuardBackoff    = time.Second
	walGuardMaxBackoff = 30 * time.Second
)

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
}

func startWALGuard(d *DB) *walGuard {
	g := &walGuard{db: d, quit: make(chan struct{}), done: make(chan struct{})}
	go g.run()
	return g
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
	t := time.NewTicker(walGuardInterval)
	defer t.Stop()
	defeats := 0
	for {
		select {
		case <-g.quit:
			return
		case <-t.C:
		}
		// An open write pass holds the write transaction the RESTART would
		// need; the pass's own end checkpoints (CheckpointPassive).
		if g.db.autocheckpointOff.Load() || (g.db.hub != nil && g.db.hub.current() != nil) {
			continue
		}
		fi, err := os.Stat(g.db.path + "-wal")
		if err != nil || fi.Size() < WALGuardThresholdBytes {
			continue
		}
		if g.restart() {
			defeats = 0
			continue
		}
		defeats++
		select {
		case <-g.quit:
			return
		case <-time.After(walGuardPause(defeats)):
		}
	}
}

// restart runs one RESTART checkpoint; false when readers defeated it.
func (g *walGuard) restart() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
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
	err = conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(RESTART)").Scan(&busy, &logPages, &done)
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
