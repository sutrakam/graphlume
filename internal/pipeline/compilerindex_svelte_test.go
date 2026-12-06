package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// repoWithComponent writes a TypeScript project with one Svelte component,
// src/C.svelte, and a committed index of a.ts and the component.
func repoWithComponent(t *testing.T, component string) (string, *registry.Registry, int64) {
	t.Helper()
	root := t.TempDir()
	t.Setenv(SCIPCacheEnv, filepath.Join(root, ".graphlume", "scip"))
	for p, content := range map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n", "src/C.svelte": component} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := []model.File{
		{Path: "a.ts", Language: "typescript", ContentHash: "v1"},
		{Path: "src/C.svelte", Language: "svelte", ContentHash: "s1"},
	}
	// hello in a.ts and x in the component, on the lines (1-based) where the
	// fake scip-typescript defines them.
	syms := []model.Symbol{
		{Kind: model.KindFunction, Name: "hello", FQN: "a.ts:hello", Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 3}}},
		{Kind: model.KindVariable, Name: "x", FQN: "src/C.svelte:x", Range: model.Range{Start: model.Position{Line: 2}, End: model.Position{Line: 2}}},
	}
	for i := range files {
		fid, err := w.AddFile(ctx, &files[i])
		if err != nil {
			t.Fatal(err)
		}
		syms[i].FileID, syms[i].Confidence, syms[i].Source = fid, model.ConfidenceHigh, model.SourceSourceCode
		if _, err := w.AddSymbol(ctx, &syms[i]); err != nil {
			t.Fatal(err)
		}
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
	return root, reg, run.ID
}

func TestCompilerIndexersKeepNoSvelteMirrorInTheIndex(t *testing.T) {
	// No svelte2tsx under this HOME: the component gets the <script>-only
	// mirror, whose name must still never reach the index.
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	root, reg, runID := repoWithComponent(t, "<script lang=\"ts\">\nlet x = 1;\n</script>\n<p>{x}</p>\n")
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}, svelteMirror: true}
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake})
	if out.Err != nil || len(out.Steps) != 1 || !out.Steps[0].Ran || out.Steps[0].Skipped != "" {
		t.Fatalf("steps %+v, err %v: want one run, imported", out.Steps, out.Err)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "C.svelte.ts")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the mirror is still in the repository: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".graphlume", "scip", "typescript.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(".svelte.ts")) {
		t.Error("the kept index names the mirror")
	}
	var idx scippb.Index
	if err := proto.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	var doc *scippb.Document
	for _, d := range idx.GetDocuments() {
		if d.GetRelativePath() == "src/C.svelte" {
			doc = d
		}
	}
	if doc == nil || len(doc.GetOccurrences()) != 1 {
		t.Fatalf("documents %v: want src/C.svelte with its one occurrence", idx.GetDocuments())
	}
	if r, _ := doc.GetOccurrences()[0].SourceRange(); r.Start.Line != 1 || r.Start.Character != 4 || r.End.Character != 5 {
		t.Errorf("x at %v, want line 1 columns 4-5", r)
	}
	if notes := strings.Join(out.Steps[0].Notes, "\n"); !strings.Contains(notes, "1 Svelte component read as its <script> blocks only") {
		t.Errorf("notes %q: want how the component was read", notes)
	}
	// Nor the graph the index was imported into: no file, symbol or edge
	// names a mirror, in any field.
	if out.ImportedInto == 0 || out.Imported() != 1 {
		t.Fatalf("imported %d indexes into run %d (%v): want the one index imported", out.Imported(), out.ImportedInto, out.Steps[0].Err)
	}
	if imp := out.Steps[0].Import; imp.SymbolsMatched != 2 || out.Proof.Files != 2 {
		t.Errorf("import %+v, proof %+v: want hello and the component's x matched, both files covered", imp, out.Proof)
	}
	gotFiles, err := reg.Files(ctx, out.ImportedInto)
	if err != nil {
		t.Fatal(err)
	}
	syms, err := reg.Symbols(ctx, out.ImportedInto)
	if err != nil {
		t.Fatal(err)
	}
	edges, err := reg.Edges(ctx, out.ImportedInto)
	if err != nil {
		t.Fatal(err)
	}
	for what, v := range map[string]any{"files": gotFiles, "symbols": syms, "edges": edges} {
		if s := fmt.Sprintf("%+v", v); strings.Contains(s, ".svelte.ts") {
			t.Errorf("the graph's %s name a mirror: %s", what, s)
		}
	}
}

// withSvelte2TSX gives the pass a converter: what GraphLume takes for the
// pinned svelte2tsx closure (package.json files) in a temporary toolchain
// directory, and a Svelte config in the repository.
func withSvelte2TSX(t *testing.T, root string) {
	t.Helper()
	t.Setenv(indexer.ToolchainDirEnv, t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := indexer.Svelte2TSXPin()
	m, ok := indexer.NPMManifestFor(indexer.Svelte2TSX)
	if !ok {
		t.Fatal("no svelte2tsx closure")
	}
	base := indexer.ToolchainDir(indexer.Svelte2TSX, pin.Version)
	for _, pk := range append([]indexer.NPMPackage{m.Top}, m.Deps...) {
		dir := filepath.Join(base, filepath.FromSlash(pk.Dir()))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"`+pk.Name+`","version":"`+pk.Version+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "svelte.config.js"), []byte("export default {};\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repoFiles lists the files under root outside .graphlume, slash paths.
func repoFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		if d.IsDir() {
			if rel == ".graphlume" {
				return filepath.SkipDir
			}
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// A svelte2tsx process that fails as a whole (a crash, a kill, a timeout)
// leaves every component <script>-only: that index is imported, but not
// kept under the svelte2tsx key, so the next pass runs again. svelte2tsx
// refusing a component is its answer for that text, and is kept.
func TestCompilerIndexersDoNotKeepAnIndexWhoseSvelte2TSXFailed(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		exit  int
		runs2 int
	}{{"process failed", 1, 2}, {"components refused", 0, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			root, reg, runID := repoWithComponent(t, "<script lang=\"ts\">\nlet x = 1;\n</script>\n<p>{x}</p>\n")
			withSvelte2TSX(t, root)
			fake := &fakeIndexers{
				present: map[string]bool{"node": true, "scip-typescript": true},
				svelte2tsx: func(context.Context, indexer.Command) (indexer.Result, error) {
					// Exit 0 with no output: every component refused.
					return indexer.Result{ExitCode: tc.exit, Stderr: []byte("node: killed")}, nil
				},
			}
			opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
			first := RunCompilerIndexers(ctx, reg, runID, opts)
			if first.Err != nil || len(first.Steps) != 1 || !first.Steps[0].Ran || first.Imported() != 1 {
				t.Fatalf("first pass %+v, %v: want the index run and imported", first.Steps, first.Err)
			}
			second := RunCompilerIndexers(ctx, reg, runID, opts)
			if second.Err != nil {
				t.Fatal(second.Err)
			}
			if got := fake.indexRuns("scip-typescript"); got != tc.runs2 {
				t.Errorf("scip-typescript ran %d times in two passes, want %d", got, tc.runs2)
			}
		})
	}
}

// svelte2tsx runs before anything is staged in the repository, so a pass
// killed or cancelled while it runs leaves nothing there, recorded or not.
func TestCompilerIndexersConvertSvelteBeforeStagingAnything(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
	}{{"failed", false}, {"cancelled", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			root, reg, runID := repoWithComponent(t, "<script lang=\"ts\">\nlet x = 1;\n</script>\n<p>{x}</p>\n")
			withSvelte2TSX(t, root)
			// A Vue component and a Python project: their stagers write too.
			for p, content := range map[string]string{
				"src/V.vue":   "<script lang=\"ts\">\nexport const v = 1;\n</script>\n",
				"py/setup.py": "", "py/src/m/__init__.py": "x = 1\n",
			} {
				full := filepath.Join(root, filepath.FromSlash(p))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			before := repoFiles(t, root)
			converted := false
			fake := &fakeIndexers{
				present: map[string]bool{"node": true, "scip-typescript": true, "scip-python": true},
				svelte2tsx: func(ctx context.Context, _ indexer.Command) (indexer.Result, error) {
					converted = true
					if during := repoFiles(t, root); strings.Join(during, "\n") != strings.Join(before, "\n") {
						t.Errorf("staged while svelte2tsx runs: %v, before %v", during, before)
					}
					if _, err := os.Stat(filepath.Join(root, ".graphlume", "scip", stagingLedger)); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("a staging ledger exists while svelte2tsx runs: %v", err)
					}
					if tc.cancel {
						cancel()
						return indexer.Result{}, ctx.Err()
					}
					return indexer.Result{ExitCode: 1}, nil
				},
			}
			RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake})
			if !converted {
				t.Fatal("svelte2tsx was not run")
			}
			if after := repoFiles(t, root); strings.Join(after, "\n") != strings.Join(before, "\n") {
				t.Errorf("left in the repository: %v, before %v", after, before)
			}
			if _, err := os.Stat(filepath.Join(root, ".graphlume", "scip", stagingLedger)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a staging ledger was left: %v", err)
			}
		})
	}
}
