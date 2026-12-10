package store

import (
	"context"
	"strings"
	"testing"
)

// TestMigrateDownNamesTheDataItDrops pins that stepping back over a migration
// whose down step drops data the index cannot rebuild (model-written notes)
// is announced before it runs.
func TestMigrateDownNamesTheDataItDrops(t *testing.T) {
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	latest, _ := LatestVersion()
	losses, err := DownLosses(ctx, db.DB, latest-2)
	if err != nil {
		t.Fatal(err)
	}
	if len(losses) != 1 || !strings.Contains(losses[0], "llm_notes") {
		t.Fatalf("DownLosses = %v, want the llm_notes loss named", losses)
	}
	if l, _ := DownLosses(ctx, db.DB, latest); len(l) != 0 {
		t.Fatalf("no step back, yet losses %v", l)
	}
}
