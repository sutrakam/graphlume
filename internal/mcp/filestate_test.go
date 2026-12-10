package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fsx "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestFileStateNamesFilesChangedOnDisk: when the edit check could not catch
// up, an answer resting on a file whose text on disk is not what was indexed
// opens UNRELIABLE and names it; when the check caught up, it is not checked.
func TestFileStateNamesFilesChangedOnDisk(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a.go", "b.go"} {
		f := model.File{Path: p, Language: "go", ParseStatus: "ok", ContentHash: fsx.HashBytes([]byte("package a\n"))}
		if _, err := w.AddFile(ctx, &f); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte("package a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.RepoRoot = root
	s := &Server{deps: Deps{Registry: reg, Config: cfg}}
	answer := func() *Response {
		return &Response{IndexRevision: run.ID, Items: []Item{{Kind: "symbol", Path: "a.go"}, {Kind: "symbol", Path: "b.go"}}}
	}

	caught := answer()
	s.fileStateNotes(withRefresh(ctx, RefreshOutcome{LastCheck: time.Now()}), caught)
	if caught.staleClause != "" {
		t.Fatalf("a check that caught up still compared files: %q", caught.staleClause)
	}

	behind := answer()
	s.fileStateNotes(withRefresh(ctx, RefreshOutcome{LastCheck: time.Now(), Busy: true}), behind)
	if !strings.Contains(behind.staleClause, "b.go") || strings.Contains(behind.staleClause, "a.go") {
		t.Fatalf("stale clause = %q, want b.go only", behind.staleClause)
	}
	if lead := behind.lead(); !strings.HasPrefix(lead, leadUnreliable) || !strings.Contains(lead, "b.go") {
		t.Fatalf("lead = %q", lead)
	}
}
