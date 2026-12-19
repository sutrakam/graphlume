package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A reader that holds its snapshot defeats every RESTART, so past the
// writer's limit the backstop cannot reset the log however long it waits.
// It waited walGuardBusy before every write all the same: 30 writes took
// 61 s. After a defeat it now holds off, and the writes go through.
func TestAPinnedReaderDoesNotStallEveryWritePastTheLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("writes past the 64 MiB limit")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pinned.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecWrite(ctx, `CREATE TABLE t(id INTEGER PRIMARY KEY, b BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecWrite(ctx, `INSERT INTO t(b) VALUES (zeroblob(100))`); err != nil {
		t.Fatal(err)
	}
	reader, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Rollback() }()
	var n int
	if err := reader.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}

	blob := strings.Repeat("x", 1<<20)
	write := func() time.Duration {
		t.Helper()
		start := time.Now()
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO t(b) VALUES (?)`, blob); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	for i := 0; ; i++ {
		write()
		if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() >= walWriterLimitBytes {
			break
		}
		if i > 200 {
			t.Fatal("the log never reached the writer's limit: the reader does not pin it")
		}
	}
	const writes = 30
	stalled := 0
	start := time.Now()
	for i := 0; i < writes; i++ {
		if write() >= walGuardBusy/2 {
			stalled++
		}
	}
	// An attempt between two hold-offs may cost one wait; before, every one
	// of the 30 did.
	if stalled > 4 {
		t.Errorf("%d of %d writes past the limit waited for a checkpoint the reader defeats (%v in all)", stalled, writes, time.Since(start).Round(time.Millisecond))
	}
	t.Logf("%d writes past the limit: %v, %d waited", writes, time.Since(start).Round(time.Millisecond), stalled)

	// Once the reader has gone the log is reset again (the hold-off the
	// defeats earned is cleared here so the test need not sit it out).
	_ = reader.Rollback()
	db.guard.note(true)
	deadline := time.Now().Add(20 * time.Second)
	for {
		write()
		if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() < walWriterLimitBytes {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the log was not reset after the reader left")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Once a log has grown past the guard's threshold and been checkpointed, the
// guard is quiet again. The checkpoint left the file its size, and the guard
// reads the size of the file, so it checkpointed on every tick from then on.
func TestTheGuardIsQuietAfterItResetsALargeLog(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "large.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecWrite(ctx, `CREATE TABLE t(id INTEGER PRIMARY KEY, b BLOB)`); err != nil {
		t.Fatal(err)
	}
	// One transaction larger than the threshold: no reader is involved.
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	blob := strings.Repeat("x", 1<<20)
	for i := 0; i < WALGuardThresholdBytes/(1<<20)+4; i++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO t(b) VALUES (?)`, blob); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() < WALGuardThresholdBytes {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the guard did not reset the log")
		}
		time.Sleep(10 * time.Millisecond)
	}
	before := db.guard.checkpoints.Load()
	for i := 0; i < 50; i++ {
		if _, err := db.ExecWrite(ctx, `INSERT INTO t(b) VALUES (zeroblob(10))`); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := db.guard.checkpoints.Load() - before; n > 1 {
		t.Errorf("the guard ran %d checkpoints during 50 small writes after the log was reset", n)
	}
}

// The backstop is the ceiling for when the guard is backing off, so the
// guard's hold-off must not silence it. When the two shared one hold-off,
// a guard RESTART that four short readers defeated let every commit append
// for the whole backoff, and the soak's log peaked at 108-143 MB.
func TestTheBackstopResetsTheLogWhileTheGuardHoldsOff(t *testing.T) {
	if testing.Short() {
		t.Skip("writes past the 64 MiB limit")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "held.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.guard.stop()
	if _, err := db.ExecWrite(ctx, `CREATE TABLE t(id INTEGER PRIMARY KEY, b BLOB)`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	blob := strings.Repeat("x", 1<<20)
	for i := 0; i < walWriterLimitBytes/(1<<20)+4; i++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO t(b) VALUES (?)`, blob); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() < walWriterLimitBytes {
		t.Fatalf("setup: the log did not pass the writer's limit (%v)", err)
	}
	db.guard.note(false) // the guard's last RESTART was defeated
	tx, err = db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t(b) VALUES (zeroblob(10))`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() >= walWriterLimitBytes {
		t.Fatalf("-wal is %d bytes after a write past the limit while the guard held off (%v)", fi.Size(), err)
	}
}
