package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRecycleIdleClosesIdleReaders(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "r.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for i := 0; i < 4; i++ {
		var x int
		_ = db.QueryRowContext(ctx, `SELECT 1`).Scan(&x)
	}
	if db.Stats().Idle == 0 {
		t.Skip("no idle connection to recycle")
	}
	db.RecycleIdle()
	if n := db.Stats().Idle; n != 0 {
		t.Fatalf("%d idle connections kept their old statistics", n)
	}
	var x int
	if err := db.QueryRowContext(ctx, `SELECT 1`).Scan(&x); err != nil {
		t.Fatalf("the pool does not work after RecycleIdle: %v", err)
	}
}
