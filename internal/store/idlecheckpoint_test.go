package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIdleCheckpointTruncatesWAL(t *testing.T) {
	old := idleCheckpointAfter
	idleCheckpointAfter = 100 * time.Millisecond
	defer func() { idleCheckpointAfter = old }()

	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "i.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `CREATE TABLE t (a TEXT)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := w.ExecContext(ctx, `INSERT INTO t VALUES (hex(randomblob(512)))`); err != nil {
			t.Fatal(err)
		}
	}
	walPath := db.Path() + "-wal"
	fi, err := os.Stat(walPath)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("expected a non-empty WAL after writes, got %v, %v", fi, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if fi, err := os.Stat(walPath); err == nil && fi.Size() == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("WAL was not truncated after the store went idle")
}
