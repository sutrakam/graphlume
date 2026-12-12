package cli

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// ciArtifact writes what the Action uploads for one TypeScript project: its
// index and the sidecar recording the hash CI saw for each source file.
func ciArtifact(t *testing.T, hashes map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	var docs []*scippb.Document
	for path := range hashes {
		sym := "scip-typescript npm proj 1.0.0 `" + path + "`/hello()."
		o := &scippb.Occurrence{Symbol: sym, SymbolRoles: int32(scippb.SymbolRole_Definition)}
		o.SetSourceRange(scippb.Range{Start: scippb.Position{Line: 0, Character: 9}, End: scippb.Position{Line: 0, Character: 14}})
		docs = append(docs, &scippb.Document{RelativePath: path, Language: "typescript",
			PositionEncoding: scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart,
			Symbols:          []*scippb.SymbolInformation{{Symbol: sym, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"}},
			Occurrences:      []*scippb.Occurrence{o}})
	}
	raw, err := proto.Marshal(&scippb.Index{
		Metadata:  &scippb.Metadata{ProjectRoot: "file:///home/runner/work/repo", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "0.4.0"}},
		Documents: docs,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "typescript.scip"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	side, _ := json.Marshal(map[string]any{"key": "ci", "size": len(raw), "language": "typescript", "dir": ".",
		"files": hashes, "tool_version": "0.4.0"})
	if err := os.WriteFile(filepath.Join(dir, "typescript.key"), side, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fileHash(t *testing.T, root, path string) string {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var h string
	if err := db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE path = ? ORDER BY index_run_id DESC LIMIT 1`, path).Scan(&h); err != nil {
		t.Fatal(err)
	}
	return h
}

type scipPullJSON struct {
	Indexes []struct {
		Dir       string `json:"dir"`
		Documents int    `json:"documents"`
		Matched   int    `json:"matched"`
		Code      string `json:"code"`
	} `json:"indexes"`
}

func TestSCIPPullImportsOnlyUnchangedFiles(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"package.json": `{"name":"proj"}`,
		"a.ts":         "function hello() {\n}\n",
		"b.ts":         "function hello() {\n}\n",
	})
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	// a.ts is as CI saw it; b.ts was edited since.
	art := ciArtifact(t, map[string]string{"a.ts": fileHash(t, root, "a.ts"), "b.ts": "hash-ci-saw"})
	out, err := run(t, root, "--json", "scip", "pull", "--from", art)
	if err != nil {
		t.Fatalf("scip pull: %v\n%s", err, out)
	}
	var rep scipPullJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(rep.Indexes) != 1 || rep.Indexes[0].Matched != 1 || rep.Indexes[0].Documents != 2 || rep.Indexes[0].Code != "" {
		t.Fatalf("pulled %+v: want 1 of 2 files imported", rep.Indexes)
	}
	pulledDir, perr := pipeline.PulledCacheDir(root)
	if perr != nil {
		t.Fatal(perr)
	}
	if _, err := os.Stat(filepath.Join(pulledDir, "typescript.key")); err != nil {
		t.Errorf("the pulled index is not kept for resolve to adopt: %v", err)
	}

	stale := ciArtifact(t, map[string]string{"a.ts": "old", "b.ts": "old"})
	out, err = run(t, root, "--json", "scip", "pull", "--from", stale)
	if err != nil {
		t.Fatalf("scip pull (stale): %v\n%s", err, out)
	}
	rep = scipPullJSON{}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Indexes) != 1 || rep.Indexes[0].Code != "stale_artifact" {
		t.Fatalf("pulled %+v: want stale_artifact", rep.Indexes)
	}
}

func TestSCIPArtifactZipIsTreatedAsHostile(t *testing.T) {
	mk := func(entries map[string]string) string {
		p := filepath.Join(t.TempDir(), "a.zip")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		for name, body := range entries {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write([]byte(body))
		}
		_ = zw.Close()
		_ = f.Close()
		return p
	}
	for name, entries := range map[string]map[string]string{
		"traversal":   {"../evil.scip": "x", "../evil.key": "{}"},
		"nested":      {"sub/go.scip": "x", "sub/go.key": "{}"},
		"other file":  {"go.scip": "x", "go.key": "{}", "run.sh": "#!/bin/sh"},
		"no sidecar":  {"go.scip": "x"},
		"no index":    {"go.key": "{}"},
		"hidden name": {".go.scip": "x", ".go.key": "{}"},
	} {
		if err := extractSCIPArtifact(mk(entries), t.TempDir()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	old := maxSCIPArtifactBytes
	maxSCIPArtifactBytes = 10
	defer func() { maxSCIPArtifactBytes = old }()
	if err := extractSCIPArtifact(mk(map[string]string{"go.scip": strings.Repeat("x", 20), "go.key": "{}"}), t.TempDir()); err == nil {
		t.Error("an artifact over the size cap was accepted")
	}
	maxSCIPArtifactBytes = old
	if err := extractSCIPArtifact(mk(map[string]string{"go.scip": "x", "go.key": "{}"}), t.TempDir()); err != nil {
		t.Errorf("a well-formed artifact was refused: %v", err)
	}
}

func TestSCIPPullRequiredAttestationRefusesAndAutoRecords(t *testing.T) {
	skipUnlessSlow(t)
	gh := installFakeGH(t)
	root := isolate(t)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	writeFiles(t, root, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	gitRun(t, root, "init", "-q", "-b", "main")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "one")
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	art := ciArtifact(t, map[string]string{"a.ts": fileHash(t, root, "a.ts")})
	scip, err := os.ReadFile(filepath.Join(art, "typescript.scip"))
	must(t, err)
	key, err := os.ReadFile(filepath.Join(art, "typescript.key"))
	must(t, err)
	gh.serveSCIP(t, headOf(t, root), 7, buildZip(t, zipEntry{name: "typescript.scip", data: scip}, zipEntry{name: "typescript.key", data: key}))
	pulled, perr := pipeline.PulledCacheDir(root)
	must(t, perr)

	// 1. required, and gh finds no attestation: refused, nothing imported.
	_, err = run(t, root, "scip", "pull", "--repo", "acme/shop", "--attestation", "required")
	if err == nil || !strings.Contains(err.Error(), "attestation") {
		t.Fatalf("want a refusal naming the attestation, got %v", err)
	}
	if _, err := os.Stat(pulled); err == nil {
		t.Error("a refused pull imported the compiler indexes")
	}

	// 2. auto: imported, and the record says it was not attested.
	if out, err := run(t, root, "scip", "pull", "--repo", "acme/shop"); err != nil {
		t.Fatalf("scip pull: %v\n%s", err, out)
	}
	rec, ok := proofsource.Load(filepath.Join(root, IndexDir))
	if !ok || rec.Origin != proofsource.OriginSCIPPull || rec.RunID != 1007 || rec.Attested {
		t.Fatalf("record = %+v, %v", rec, ok)
	}

	// 3. --from has no run to attest.
	_, err = run(t, root, "scip", "pull", "--from", art, "--attestation", "required")
	if err == nil || !strings.Contains(err.Error(), "--from") {
		t.Fatalf("want a refusal naming --from, got %v", err)
	}
}
