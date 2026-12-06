package pipeline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

// pullFromCI moves what a first resolve cached into the pulled directory, as
// `graphlume scip pull` would leave an artifact CI built, and removes the
// local cache so only the pulled copy can satisfy the next run.
func pullFromCI(t *testing.T, root string) {
	t.Helper()
	cache := filepath.Join(root, ".graphlume", "scip")
	pulled, err := PulledCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pulled, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"typescript.scip", "typescript.key"} {
		if err := os.Rename(filepath.Join(cache, name), filepath.Join(pulled, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMatchingArtifactSkipsTheIndexer(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil || !out.Steps[0].Ran {
		t.Fatalf("CI's run: %+v", out)
	}
	pullFromCI(t, root)
	// The run CI imported into is not this one: nothing of it is recorded.
	forgetImports(t, db)

	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil || !out.Steps[0].Reused || out.Steps[0].Ran {
		t.Fatalf("steps %+v: want the pulled index adopted, not the indexer run", out.Steps)
	}
	if got := fake.indexRuns("scip-typescript"); got != 1 {
		t.Errorf("scip-typescript indexed %d times, want 1 (CI's run only)", got)
	}
	if out.Proof.Files != 1 {
		t.Errorf("the adopted index was not imported: proof %+v", out.Proof)
	}
}

func TestStaleArtifactIsIgnored(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
	if out := RunCompilerIndexers(ctx, reg, runID, opts); out.Err != nil {
		t.Fatal(out.Err)
	}
	pullFromCI(t, root)
	if _, err := db.ExecContext(ctx, `UPDATE files SET content_hash = 'edited' WHERE path = 'a.ts'`); err != nil {
		t.Fatal(err)
	}

	got, err := ImportPulled(ctx, reg, runID, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Code != CodeStaleArtifact || got[0].Matched != 0 || got[0].Import.Ingest.Documents != 0 {
		t.Fatalf("pulled %+v: want it ignored as stale, unread", got)
	}
	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if !out.Steps[0].Ran {
		t.Fatalf("steps %+v: a stale pulled index must not stand in for the indexer", out.Steps)
	}
}

func TestPartialMatchImportsOnlyMatchingDocuments(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	// b.ts is in the index, edited since CI built its document.
	if _, err := db.ExecContext(ctx, `INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, 'b.ts', 'typescript', 'edited')`, runID); err != nil {
		t.Fatal(err)
	}
	pulled, err := PulledCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pulled, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := func(path string) *scippb.Document {
		sym := "scip-typescript npm proj 1.0.0 `" + path + "`/hello()."
		o := &scippb.Occurrence{Symbol: sym, SymbolRoles: int32(scippb.SymbolRole_Definition)}
		o.SetSourceRange(scippb.Range{Start: scippb.Position{Line: 0, Character: 9}, End: scippb.Position{Line: 0, Character: 14}})
		return &scippb.Document{RelativePath: path, Language: "typescript",
			PositionEncoding: scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart,
			Symbols:          []*scippb.SymbolInformation{{Symbol: sym, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"}},
			Occurrences:      []*scippb.Occurrence{o}}
	}
	raw, err := proto.Marshal(&scippb.Index{
		Metadata:  &scippb.Metadata{ProjectRoot: "file:///ci/build", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "1.2.3"}},
		Documents: []*scippb.Document{doc("a.ts"), doc("b.ts")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pulled, "typescript.scip"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	side, _ := json.Marshal(cacheSidecar{Key: "ci", Size: int64(len(raw)), Language: "typescript", Dir: ".",
		Files: map[string]string{"a.ts": "v1", "b.ts": "ci-hash"}, ToolVersion: "1.2.3"})
	if err := os.WriteFile(filepath.Join(pulled, "typescript.key"), side, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ImportPulled(ctx, reg, runID, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Code != "" || got[0].Matched != 1 || got[0].Documents != 2 {
		t.Fatalf("pulled %+v: want 1 of 2 files matched and imported", got)
	}
	ing := got[0].Import.Ingest
	if ing.DocumentsSkipped != 1 || ing.DocumentsMatched != 1 {
		t.Errorf("ingest skipped %d matched %d: want b.ts left out and a.ts imported", ing.DocumentsSkipped, ing.DocumentsMatched)
	}
	if got[0].Import.SymbolsMatched != 1 {
		t.Errorf("symbols matched %d, want a.ts's hello", got[0].Import.SymbolsMatched)
	}

	// Partial is not enough to stand in for the indexer.
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake})
	if !out.Steps[0].Ran {
		t.Errorf("steps %+v: a partly matching pulled index stood in for the indexer", out.Steps)
	}
}

func writeSidecarFile(t *testing.T, path string, sc cacheSidecar) {
	t.Helper()
	raw, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImportPulledRefusesAnotherBuildConfiguration(t *testing.T) {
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
	keyPath := filepath.Join(pulled, "typescript.key")
	sc, ok := readSidecar(keyPath)
	if !ok {
		t.Fatal("no sidecar")
	}
	if sc.BuildInputs == "" || sc.BuildConfig == "" {
		t.Fatalf("sidecar records no build digests: %+v", sc)
	}

	sc.BuildInputs = "0000000000000000000000000000000000000000000000000000000000000000"
	writeSidecarFile(t, keyPath, sc)
	got, err := ImportPulled(ctx, reg, runID, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Code != CodeConfigMismatch {
		t.Fatalf("got %+v, want one config_mismatch", got)
	}

	sc.BuildInputs = buildInputsDigest(root, root)
	writeSidecarFile(t, keyPath, sc)
	got, _ = ImportPulled(ctx, reg, runID, root)
	if len(got) != 1 || got[0].Code == CodeConfigMismatch {
		t.Fatalf("a matching build configuration was refused: %+v", got)
	}

	// adoptPulled: another BuildConfig is not adopted; the indexer runs.
	sc.BuildConfig = "other"
	writeSidecarFile(t, keyPath, sc)
	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil || !out.Steps[0].Ran {
		t.Fatalf("steps %+v: a pulled index of another build config must not be adopted", out.Steps)
	}
}

func TestBuildInputsIgnoresDependencyDirectoryTimes(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"x"}`), 0o600)
	_ = os.MkdirAll(filepath.Join(root, "node_modules"), 0o750)
	a := buildInputsDigest(root, root)
	now := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(root, "node_modules"), now, now)
	if b := buildInputsDigest(root, root); a != b {
		t.Fatal("node_modules mtime moved the build-inputs digest")
	}
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"y"}`), 0o600)
	if c := buildInputsDigest(root, root); c == a {
		t.Fatal("a package.json change did not move the digest")
	}
}
