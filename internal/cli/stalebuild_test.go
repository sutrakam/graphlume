package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// The note on an index another build wrote gives advice that works: `index`
// re-binds an earlier build's index and leaves a later build's alone.
func TestStaleAgainstAdvisesByWhichBuildIsLater(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db, registry.WithProducerVersion("1.2.0"))
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	for running, want := range map[string]string{
		"1.1.0": "graphlume index --full", "1.3.0": "Re-index to refresh", "1.2.0": "",
	} {
		got := staleAgainst(ctx, reg, run.ID, running)
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("running %s: note = %q, want it to say %q", running, got, want)
		}
	}
}
