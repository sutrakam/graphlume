package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/pdg"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const pdgSource = "package pkg\n\nfunc Handle(r *Req) int {\n\tn := 0\n\tif r.Admin {\n\t\tn = 2\n\t\tdeleteAll(r)\n\t}\n\treturn n\n}\n"

// pdgServer is a server over an index holding pkg/handle.go, with metaDir as
// its index directory.
func pdgServer(t *testing.T, metaDir string) *Server {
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
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	file := model.File{Path: "pkg/handle.go", Language: "go", ContentHash: "hpdg", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &file)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.IndexFileText(ctx, fid, file.Path, pdgSource); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	cfg.MCPProfile = config.MCPCompact
	srv, err := New(Deps{Registry: reg, Graph: graph.New(db), Config: cfg, MetaDir: metaDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := pdg.Save(metaDir, pdg.Record{Run: run.ID, Files: 1, Functions: 1}); err != nil {
		t.Fatal(err)
	}
	return srv
}

// TestGatesAndFlowsToActions: with the record index --pdg leaves, gates
// names the guarding if and flows_to the definitions reaching a line; without
// it both say the graph is off.
func TestGatesAndFlowsToActions(t *testing.T) {
	meta := t.TempDir()
	sess := connectTo(t, pdgServer(t, meta))

	out := resultText(callTool(t, sess, "graphlume", map[string]any{"action": "gates", "path": "pkg/handle.go", "line": 7}))
	if !strings.Contains(out, "gate Handle  pkg/handle.go:5") || !strings.Contains(out, "branch taken: true") {
		t.Fatalf("gates answer lacks the guarding if at line 5:\n%s", out)
	}
	out = resultText(callTool(t, sess, "graphlume", map[string]any{"action": "flows_to", "path": "pkg/handle.go", "line": 9, "name": "n"}))
	if !strings.Contains(out, "pkg/handle.go:4") || !strings.Contains(out, "pkg/handle.go:6") {
		t.Fatalf("flows_to answer lacks the definitions of n at lines 4 and 6:\n%s", out)
	}

	if err := os.Remove(pdg.RecordPath(meta)); err != nil {
		t.Fatal(err)
	}
	out = resultText(callTool(t, sess, "graphlume", map[string]any{"action": "gates", "path": "pkg/handle.go", "line": 7}))
	if !strings.Contains(out, "index --pdg") {
		t.Fatalf("without the record, gates should say the graph is off:\n%s", out)
	}
}

// TestTaintSinkNamesItsGates: with the graph on, a taint path's sink line is
// explained by the conditions guarding it.
func TestTaintSinkNamesItsGates(t *testing.T) {
	ctx := context.Background()
	srv := pdgServer(t, t.TempDir())
	runID, _, err := srv.currentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	note := srv.pdgGatesNote(ctx, runID, "pkg/handle.go", 7, map[string]*pdg.File{})
	if want := "pkg/handle.go:7 runs only when the conditions at line(s) 5 (true) take those branches"; note != want {
		t.Fatalf("note = %q, want %q", note, want)
	}
	if note := srv.pdgGatesNote(ctx, runID, "pkg/handle.go", 4, map[string]*pdg.File{}); note != "" {
		t.Fatalf("an unguarded line got a note: %q", note)
	}
}
