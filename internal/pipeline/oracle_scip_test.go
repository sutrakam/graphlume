package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"github.com/sutrakam/graphlume/internal/registry"
)

// shiftedRestoreIndex is what the compiler writes once a line is added above
// target in src/other.rs: target's definition is on line 1, not 0.
func shiftedRestoreIndex() []*scippb.Document {
	docs := restoreIndex()
	docs[1].Occurrences = []*scippb.Occurrence{defOcc(restoreTarget, 1, 7, 13, 1, 2)}
	return docs
}

// scipFull indexes tree, resolves it, and runs the stand-in indexer over docs.
func scipFull(t *testing.T, tree map[string]string, docs []*scippb.Document) *harness {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t, tree)
	h.fullResolve(false)
	bins, scratch := t.TempDir(), t.TempDir()
	fixture, logFile := filepath.Join(scratch, "rust.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "rust-analyzer", docs...)
	standIn(t, bins, "rust-analyzer", rustAnalyzerBanner, " --output", fixture, logFile)
	if err := os.WriteFile(filepath.Join(bins, "cargo"), []byte("#!/bin/sh\necho "+cargoBanner+"\n"), 0o755); err != nil { //nolint:gosec // G306: a test executable
		t.Fatal(err)
	}
	onlyPath(t, bins)
	probes := standInRunner{banners: map[string]string{"rust-analyzer": rustAnalyzerBanner, "cargo": cargoBanner}}
	out := RunCompilerIndexers(ctx, h.reg, h.runID, CompilerIndexOptions{Root: h.root, Config: allowAll(), AllowRepoBuild: true, Runner: probes})
	if out.Err != nil || out.Imported() != 1 {
		t.Fatalf("stand-in pass: imported %d, err %v", out.Imported(), out.Err)
	}
	if err := h.reg.RefreshRunStats(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	return h
}

// TestOracleSCIPRestoreTier: after the target's file is edited, an incremental
// index restores the cached proof of the call into it lowered to high, with the
// reason (the proof predates the edit); once the indexer runs again, as
// resolve runs it, the run equals a full index with a fresh proof everywhere
// except inside the edited file (correction C3), and the edge is exact in both.
func TestOracleSCIPRestoreTier(t *testing.T) {
	inc, _ := restoreRepo(t)
	edited := "// edited\npub fn target() {\n}\n"
	after := map[string]string{}
	for k, v := range restoreFiles {
		after[k] = v
	}
	after["src/other.rs"] = edited
	inc.refreshTo(restoreFiles, after, true, nil)

	if n := inc.exactFrom("caller"); n != 0 {
		t.Fatalf("exact edges from caller after the edit: %d, want 0", n)
	}
	if n, d := inc.pendingFrom("caller"); n != 1 || d != restoredDetail {
		t.Fatalf("lowered edges from caller after the edit: %d %q, want 1 %q", n, d, restoredDetail)
	}

	// resolve: the indexer reads the edited tree and proves the call again.
	bins, scratch := t.TempDir(), t.TempDir()
	fixture, logFile := filepath.Join(scratch, "rust.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "rust-analyzer", shiftedRestoreIndex()...)
	standIn(t, bins, "rust-analyzer", rustAnalyzerBanner, " --output", fixture, logFile)
	if err := os.WriteFile(filepath.Join(bins, "cargo"), []byte("#!/bin/sh\necho "+cargoBanner+"\n"), 0o755); err != nil { //nolint:gosec // G306: a test executable
		t.Fatal(err)
	}
	onlyPath(t, bins)
	probes := standInRunner{banners: map[string]string{"rust-analyzer": rustAnalyzerBanner, "cargo": cargoBanner}}
	ctx := context.Background()
	if out := RunCompilerIndexers(ctx, inc.reg, inc.runID, CompilerIndexOptions{Root: inc.root, Config: allowAll(), AllowRepoBuild: true, Runner: probes}); out.Err != nil || out.Imported() != 1 {
		t.Fatalf("stand-in pass after the edit: imported %d, err %v", out.Imported(), out.Err)
	}
	if n, _ := inc.pendingFrom("caller"); n != 0 {
		t.Fatalf("lowered edges from caller after the indexer ran again: %d, want 0", n)
	}
	if err := inc.reg.RefreshRunStats(ctx, inc.runID); err != nil {
		t.Fatal(err)
	}
	if err := inc.reg.RefreshFileRollup(ctx, inc.runID); err != nil {
		t.Fatal(err)
	}

	full := scipFull(t, after, shiftedRestoreIndex())
	opts := registry.OracleOptions{
		ExcludeFiles: map[string]bool{"src/other.rs": true},
		SkipSections: map[string]bool{"compiler_coverage": true, "coverage_files": true, "coverage_imports": true},
	}
	compareOracle(t, "scip/restore/excluding-edited", inc, full, opts)
	if got, want := inc.exactFrom("caller"), full.exactFrom("caller"); got != 1 || want != 1 {
		t.Fatalf("exact edges from caller: incremental %d, full %d; want 1 and 1", got, want)
	}
}
