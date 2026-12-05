package pipeline

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// A cached or pulled .scip is imported as compiler proof. Its sidecar records
// the SHA-256 of the file as it was written (or adopted), and every import
// path checks it: a file of the recorded size but other bytes is discarded,
// never imported.

// tamperSameSize rewrites path with from replaced by to (of the same length),
// so the file keeps its size and stays a well-formed index.
func tamperSameSize(t *testing.T, path, from, to string) {
	t.Helper()
	if len(from) != len(to) {
		t.Fatal("the replacement must keep the size")
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a test fixture
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.ReplaceAll(raw, []byte(from), []byte(to))
	if bytes.Equal(changed, raw) || len(changed) != len(raw) {
		t.Fatalf("%s holds no %q to replace", path, from)
	}
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

var tsProject = indexer.Project{Language: indexer.LangTypeScript, Dir: "."}

// TestCachedIndexOfTheSameSizeButOtherBytesIsDiscarded: the local cache.
func TestCachedIndexOfTheSameSizeButOtherBytesIsDiscarded(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil || !out.Steps[0].Ran {
		t.Fatalf("first run: %+v", out)
	}
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	sc, ok := readSidecar(sidecarPath(dir, tsProject))
	if !ok || len(sc.SHA256) != 64 {
		t.Fatalf("the sidecar records no SHA-256 of the index: %+v", sc)
	}
	tamperSameSize(t, indexPath(dir, tsProject), "hello", "jello")
	if cachedIndexValid(dir, tsProject, sc.Key) {
		t.Fatal("a same-size cached index with other bytes was accepted")
	}
	if exists(indexPath(dir, tsProject)) || exists(sidecarPath(dir, tsProject)) {
		t.Error("the tampered index and its sidecar were left in the cache")
	}

	tamperedAgain := func() {
		if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
			t.Fatal(out.Err)
		}
		tamperSameSize(t, indexPath(dir, tsProject), "hello", "jello")
	}
	tamperedAgain()
	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil || out.Steps[0].Reused || !out.Steps[0].Ran {
		t.Fatalf("steps %+v: want the tampered index discarded and the indexer run again", out.Steps)
	}
	raw, err := os.ReadFile(indexPath(dir, tsProject))
	if err != nil || bytes.Contains(raw, []byte("jello")) {
		t.Fatalf("the cache still holds the tampered index (%v)", err)
	}
}

// TestSidecarWithoutADigestIsAcceptedOnceAndStamped: a sidecar an older
// binary wrote records no digest. Its index is reused on key and size, as
// before, so no one rebuilds on upgrade, and the digest is recorded then: from
// that pass on, the index is verified.
func TestSidecarWithoutADigestIsAcceptedOnceAndStamped(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
		t.Fatal(out.Err)
	}
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	sc, _ := readSidecar(sidecarPath(dir, tsProject))
	want := sc.SHA256
	sc.SHA256 = ""
	writeSidecarFile(t, sidecarPath(dir, tsProject), sc)

	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil || !out.Steps[0].Reused || out.Steps[0].Ran {
		t.Fatalf("steps %+v: a sidecar without a digest must not force the indexer to run", out.Steps)
	}
	if got, _ := readSidecar(sidecarPath(dir, tsProject)); got.SHA256 != want {
		t.Fatalf("the reused index's digest was not recorded: %q, want %q", got.SHA256, want)
	}
	tamperSameSize(t, indexPath(dir, tsProject), "hello", "jello")
	if out := RunCompilerIndexers(ctx, reg, runID, opts); !out.Steps[0].Ran {
		t.Fatalf("steps %+v: once stamped, a tampered index must be discarded", out.Steps)
	}
}

// TestPulledIndexOfTheSameSizeButOtherBytesIsRefused: `scip pull` imports.
func TestPulledIndexOfTheSameSizeButOtherBytesIsRefused(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
		t.Fatal(out.Err)
	}
	pullFromCI(t, root)
	pulled, err := PulledCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(pulled, "typescript.scip")
	tamperSameSize(t, idx, "hello", "jello")

	got, err := ImportPulled(ctx, reg, runID, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Code != CodeDigestMismatch || got[0].Import.Ingest.Documents != 0 {
		t.Fatalf("pulled %+v: want it refused as %s, unread", got, CodeDigestMismatch)
	}
	if exists(idx) || exists(filepath.Join(pulled, "typescript.key")) {
		t.Error("the tampered pulled index and its sidecar were left behind")
	}
}

// TestPulledIndexWithoutADigestIsStampedOnImport: an artifact an older Action
// built has no digest in its sidecar; `scip pull` records the digest of the
// file it just extracted from the checked zip, so a later adoption verifies it.
func TestPulledIndexWithoutADigestIsStampedOnImport(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
		t.Fatal(out.Err)
	}
	pullFromCI(t, root)
	pulled, err := PulledCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(pulled, "typescript.key")
	sc, _ := readSidecar(key)
	want := sc.SHA256
	sc.SHA256 = ""
	writeSidecarFile(t, key, sc)
	got, err := ImportPulled(ctx, reg, runID, root)
	if err != nil || len(got) != 1 || got[0].Code != "" {
		t.Fatalf("pulled %+v (%v): want the legacy artifact imported", got, err)
	}
	if now, _ := readSidecar(key); now.SHA256 != want {
		t.Fatalf("the pulled sidecar's digest is %q, want %q", now.SHA256, want)
	}
}

// TestTamperedPulledIndexIsNotAdopted: resolve adopting a pulled index in
// place of running the indexer.
func TestTamperedPulledIndexIsNotAdopted(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
		t.Fatal(out.Err)
	}
	pullFromCI(t, root)
	pulled, err := PulledCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(pulled, "typescript.scip")
	tamperSameSize(t, idx, "hello", "jello")

	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil || !out.Steps[0].Ran {
		t.Fatalf("steps %+v: a tampered pulled index must not stand in for the indexer", out.Steps)
	}
	if got := fake.indexRuns("scip-typescript"); got != 2 {
		t.Errorf("scip-typescript indexed %d times, want 2", got)
	}
	if exists(idx) {
		t.Error("the tampered pulled index was left behind")
	}
	dir, _ := CompilerCacheDir(root)
	raw, err := os.ReadFile(indexPath(dir, tsProject))
	if err != nil || bytes.Contains(raw, []byte("jello")) {
		t.Fatalf("the local cache holds the tampered index (%v)", err)
	}
}

// TestRestoreDiscardsATamperedCachedIndex: the incremental repair re-reads a
// cached index without running the indexer; a tampered one is not read.
func TestRestoreDiscardsATamperedCachedIndex(t *testing.T) {
	h, _ := restoreRepo(t)
	ctx := context.Background()
	dir, err := CompilerCacheDir(h.root)
	if err != nil {
		t.Fatal(err)
	}
	idx, _ := filepath.Glob(filepath.Join(dir, "*.scip"))
	if len(idx) != 1 {
		t.Fatalf("cached indexes %v, want one", idx)
	}
	tamperSameSize(t, idx[0], "target", "tarqet")

	h.write("src/other.rs", "// edited\npub fn target() {\n}\n")
	changes := h.replaceWithoutRestore()
	r := RestoreCompilerProof(ctx, h.reg, h.runID, h.root, changes)
	if r.Projects != 0 || r.Restored != 0 {
		t.Fatalf("restore = %+v: a tampered cached index was read", r)
	}
	if r.Discarded != 1 {
		t.Errorf("restore = %+v, want the tampered index reported discarded", r)
	}
	if exists(idx[0]) {
		t.Error("the tampered cached index was left behind")
	}
}
