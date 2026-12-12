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
	if writer != -64000 {
		t.Errorf("writer cache_size = %d, want -64000", writer)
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
