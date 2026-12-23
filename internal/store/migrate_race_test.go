package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

// Two processes that open the same old index at once (the hub, a watcher and
// 'graphlume migrate', say) must not make one of them fail: the one that loses
// the race finds the migration already applied and moves on.
func TestConcurrentMigratorsAllSucceed(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")
	for round := 0; round < 5; round++ {
		if round > 0 {
			// Undo the newest migration as an older build would have left it.
			db, err := Open(ctx, Options{Path: path})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS file_text; DELETE FROM schema_migrations WHERE version = 18`); err != nil {
				t.Fatal(err)
			}
			_ = db.Close()
		}
		const n = 6
		var wg sync.WaitGroup
		errs := make([]error, n)
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			db, err := Open(ctx, Options{Path: path})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				_, errs[i] = Migrate(ctx, db.DB, fixedClock())
			}(i)
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d: migrator %d: %v", round, i, err)
			}
		}
	}
}
