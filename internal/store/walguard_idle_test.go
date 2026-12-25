package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// waitGuard waits for the guard to be asleep, or awake.
func waitGuard(t *testing.T, g *walGuard, asleep bool, within time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(within); g.asleep.Load() != asleep; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("asleep = %v after %s, want %v", !asleep, within, asleep)
		}
	}
}

// The guard looks at a log nothing writes a few times a second, not 200, and
// looks often again as soon as this process writes.
func TestTheGuardSlowsDownWhileNothingWrites(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "i.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	write := func(q string) {
		t.Helper()
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	write(`CREATE TABLE t (a TEXT)`)
	waitGuard(t, db.guard, true, 20*time.Second)

	const watched = time.Second
	before := db.guard.looks.Load()
	time.Sleep(watched)
	if n := db.guard.looks.Load() - before; n > 3*int64(watched/walGuardIdleInterval) {
		t.Errorf("the guard looked %d times in %s with nothing written", n, watched)
	}

	write(`INSERT INTO t VALUES ('a')`)
	waitGuard(t, db.guard, false, 20*time.Second)
	// A log that keeps changing keeps it awake.
	for start := time.Now(); time.Since(start) < walGuardQuiet+walGuardIdleInterval; time.Sleep(20 * time.Millisecond) {
		write(`INSERT INTO t VALUES ('b')`)
		if db.guard.asleep.Load() && time.Since(start) > walGuardIdleInterval {
			t.Fatal("the guard slowed down while the log was being written")
		}
	}
}
