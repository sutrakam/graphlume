package store

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReaderCacheSizeByRole(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "idx", "g.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.SeparateWriter() {
		t.Fatal("expected a separate writer")
	}
	var reader, writer int
	if err := db.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&reader); err != nil {
		t.Fatal(err)
	}
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&writer); err != nil {
		t.Fatal(err)
	}
	if reader != -8000 {
		t.Errorf("reader cache_size = %d, want -8000", reader)
	}
	if writer != -16000 {
		t.Errorf("writer cache_size = %d, want -16000", writer)
	}
	var readerMap, writerMap int64
	if err := db.QueryRowContext(ctx, `PRAGMA mmap_size`).Scan(&readerMap); err != nil {
		t.Fatal(err)
	}
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA mmap_size`).Scan(&writerMap); err != nil {
		t.Fatal(err)
	}
	if readerMap != 268435456 || writerMap != 0 {
		t.Errorf("mmap_size reader %d writer %d, want 268435456 and 0", readerMap, writerMap)
	}
}

func TestPoolCappedByGomaxprocs(t *testing.T) {
	opts := Options{Path: "x.db"}
	old := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(old)
	if got := maxOpenConns(opts); got != 2 {
		t.Errorf("maxOpenConns with GOMAXPROCS=2 = %d, want 2", got)
	}
	runtime.GOMAXPROCS(32)
	if got := maxOpenConns(opts); got != 8 {
		t.Errorf("maxOpenConns with GOMAXPROCS=32 = %d, want 8", got)
	}
}
