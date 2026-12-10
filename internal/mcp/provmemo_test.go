package mcp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// newFileServer is a server over an on-disk store, which has the separate
// writer a data_version signal needs.
func newFileServer(t *testing.T) (*Server, *registry.Registry, int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", builtSHA)
	if err != nil {
		t.Fatal(err)
	}
	seedChain(ctx, reg, run.ID)
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.MCPProfile = config.MCPFull
	srv, err := New(Deps{Registry: reg, Graph: graph.New(db), Config: cfg, MetaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return srv, reg, run.ID
}

func TestProvenanceMemoisedPerRevision(t *testing.T) {
	ctx := context.Background()
	srv, _, _ := newFileServer(t)
	for i := 0; i < 5; i++ {
		id, _, err := srv.currentRun(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_ = srv.provenanceFor(ctx, id)
		_ = srv.stagingNote(ctx, id)
		_, _, _ = srv.pendingNote(ctx, id, nil)
	}
	if got := srv.facts.reads.Load(); got != 1 {
		t.Fatalf("store facts read %d times for one revision, want 1", got)
	}
}

func TestProvenanceRefreshesAfterUpdate(t *testing.T) {
	ctx := context.Background()
	srv, reg, runID := newFileServer(t)
	id, _, _ := srv.currentRun(ctx)
	if n, _, _ := srv.pendingNote(ctx, id, nil); n != "" {
		t.Fatalf("pending note before any change: %q", n)
	}
	if err := reg.SetPendingChanges(ctx, runID, []registry.PendingChange{{Path: "a.go", Kind: "modified"}}); err != nil {
		t.Fatal(err)
	}
	id, _, _ = srv.currentRun(ctx)
	note, _, _ := srv.pendingNote(ctx, id, nil)
	if !strings.Contains(note, "1 changed file") {
		t.Fatalf("pending note after an update = %q", note)
	}
	if got := srv.facts.reads.Load(); got != 2 {
		t.Fatalf("facts read %d times across one update, want 2", got)
	}
}
