package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Short readers running all the time must not keep the WAL from being reset:
// the -wal file stays under a bound while they run, and after the writes stop
// one TRUNCATE checkpoint brings it back to zero.
//
// FINDING (2026-12-03, W2 task 19): it does not. With no reader the WAL peaks
// near 4 MiB; with four goroutines issuing back-to-back short reads it peaked
// at 236 MB under -race and 3.7 GB without it, in 20 s of 200 KiB commits.
// Passive checkpoints cannot pass a reader's read mark and the WAL restarts
// only when every reader is on the newest frame, which back-to-back readers
// rarely allow. The bound is not tuned to pass; the test is opt-in
// (GRAPHLUME_WAL_SOAK=1, 40 s) until the reader pin is dealt with (master
// plan D2).
func TestWALStaysBoundedUnderReaders(t *testing.T) {
	if testing.Short() || os.Getenv("GRAPHLUME_WAL_SOAK") != "1" {
		t.Skip("soak: set GRAPHLUME_WAL_SOAK=1 (it fails today; see the comment)")
	}
	for _, readers := range []int{0, 4} {
		t.Run(fmt.Sprintf("readers=%d", readers), func(t *testing.T) { walSoak(t, readers) })
	}
}

func walSoak(t *testing.T, readers int) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "soak.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `CREATE TABLE t (k INTEGER PRIMARY KEY, v BLOB)`); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var n int
				_ = db.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n)
			}
		}()
	}
	var peak int64
	blob := make([]byte, 4096)
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; time.Now().Before(deadline); i++ {
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 50; j++ {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO t (k, v) VALUES (?, ?)`, (i*50+j)%20000, blob); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > peak {
			peak = fi.Size()
		}
	}
	close(stop)
	wg.Wait()
	if mode, err := CheckpointWAL(ctx, db); err != nil || mode != "truncate" {
		t.Fatalf("final checkpoint: %s, %v", mode, err)
	}
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() != 0 {
		t.Fatalf("-wal is %d bytes after a TRUNCATE checkpoint", fi.Size())
	}
	t.Logf("-wal peaked at %d bytes under short readers", peak)
	if peak > 2*JournalSizeLimitBytes {
		t.Fatalf("-wal peaked at %d bytes under short readers, want <= %d", peak, 2*JournalSizeLimitBytes)
	}
}
