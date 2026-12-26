package store

import (
	"context"
	"strings"
	"testing"
)

// TestMigrateDownNamesTheDataItDrops pins that stepping back over a migration
// whose down step drops data the index cannot rebuild (model-written and
// agent notes)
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
	losses, err := DownLosses(ctx, db.DB, 41) // before llm_notes (0042)
	if err != nil {
		t.Fatal(err)
	}
	if len(losses) != 3 || !strings.Contains(losses[0], "tags and commit of every agent note") || !strings.Contains(strings.Join(losses, "\n"), "agent_notes") || !strings.Contains(strings.Join(losses, "\n"), "llm_notes") {
		t.Fatalf("DownLosses = %v, want the agent_notes and llm_notes losses named", losses)
	}
	if l, _ := DownLosses(ctx, db.DB, latest); len(l) != 0 {
		t.Fatalf("no step back, yet losses %v", l)
	}
}
