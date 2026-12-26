package pipeline

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestASiblingPackagesSourceMakesTheIndexStale: the key of packages/app moves
// with a source outside it exactly when the app uses it.
func TestASiblingPackagesSourceMakesTheIndexStale(t *testing.T) {
	t.Parallel()
	const ws = `{"workspaces":["packages/*"]}`
	pkg := func(name string, deps ...string) string {
		var d []string
		for _, n := range deps {
			d = append(d, fmt.Sprintf("%q:\"*\"", n))
		}
		return fmt.Sprintf(`{"name":%q,"main":"src/index.ts","dependencies":{%s}}`, name, strings.Join(d, ","))
	}
	type m = map[string]string
	for _, tc := range []struct {
		name    string
		disk    m                   // manifests and tsconfigs
		imports map[string][]string // of the sources; each is indexed
		dir     string              // of the project; packages/app when empty
		changed string
		stale   bool
	}{
		{"declared", m{"package.json": ws, "packages/app/package.json": pkg("app", "@x/lib"), "packages/lib/package.json": pkg("@x/lib")},
			nil, "", "packages/lib/src/deep/a.ts", true},
		{"imported, not declared", m{"package.json": ws, "packages/app/package.json": pkg("app"), "packages/lib/package.json": pkg("@x/lib")},
			map[string][]string{"packages/app/a.ts": {"@x/lib"}}, "", "packages/lib/src/index.ts", true},
		{"imported by a subpath", m{"package.json": ws, "packages/app/package.json": pkg("app"), "packages/lib/package.json": pkg("@x/lib")},
			map[string][]string{"packages/app/a.ts": {"@x/lib/util"}, "packages/lib/util.ts": nil}, "", "packages/lib/src/index.ts", true},
		{"through another package", m{"package.json": ws, "packages/app/package.json": pkg("app", "@x/lib"), "packages/lib/package.json": pkg("@x/lib", "@x/core"), "packages/core/package.json": pkg("@x/core")},
			nil, "", "packages/core/src/index.ts", true},
		{"packages that use each other", m{"package.json": ws, "packages/app/package.json": pkg("app", "@x/lib"), "packages/lib/package.json": pkg("@x/lib", "app")},
			nil, "", "packages/lib/src/index.ts", true},
		{"pnpm", m{"pnpm-workspace.yaml": "packages: ['packages/*']\n", "packages/app/package.json": pkg("app"), "packages/lib/package.json": pkg("@x/lib")},
			map[string][]string{"packages/app/a.ts": {"@x/lib"}}, "", "packages/lib/src/index.ts", true},
		{"project below its package", m{"package.json": ws, "packages/app/package.json": pkg("app", "@x/lib"), "packages/lib/package.json": pkg("@x/lib"), "packages/app/web/tsconfig.json": "{}"},
			nil, "packages/app/web", "packages/lib/src/index.ts", true},
		{"relative import, no manifest", nil,
			map[string][]string{"packages/app/a.ts": {"../shared/util"}, "packages/shared/util.ts": nil}, "", "packages/shared/other.ts", true},
		{"relative import with an extension", nil,
			map[string][]string{"packages/app/a.ts": {"../shared/util.js"}, "packages/shared/util.ts": nil}, "", "packages/shared/util.ts", true},
		{"a file above", nil,
			map[string][]string{"packages/app/a.ts": {"../../config"}, "config.ts": nil}, "", "config.ts", true},
		{"an index file above", nil,
			map[string][]string{"packages/app/a.ts": {"../.."}, "index.ts": nil}, "", "index.ts", true},
		{"what a file above imports", nil,
			map[string][]string{"packages/app/a.ts": {"../../config"}, "config.ts": {"./env/read"}, "env/read.ts": nil}, "", "env/read.ts", true},
		{"tsconfig paths", m{"tsconfig.base.json": `{"compilerOptions":{"baseUrl":".","paths":{"#lib/*":["libs/lib/src/*"]}}}`, "packages/app/tsconfig.json": `{"extends":"../../tsconfig.base.json"}`},
			map[string][]string{"packages/app/a.ts": {"#lib/x"}, "libs/lib/src/x.ts": nil}, "", "libs/lib/src/x.ts", true},
		{"tsconfig baseUrl", m{"packages/app/tsconfig.json": `{"compilerOptions":{"baseUrl":"../.."}}`},
			map[string][]string{"packages/app/a.ts": {"libs/lib/x"}, "libs/lib/x.ts": nil}, "", "libs/lib/x.ts", true},
		{"tsconfig references", m{"packages/app/tsconfig.json": `{"references":[{"path":"../lib"}]}`},
			nil, "", "packages/lib/a.ts", true},
		{"tsconfig include", m{"packages/app/tsconfig.json": `{"include":["src", "../types/**/*.d.ts"], /* why */ }`},
			nil, "", "packages/types/deep/g.d.ts", true},

		{"a package nothing uses", m{"package.json": ws, "packages/app/package.json": pkg("app", "@x/lib"), "packages/lib/package.json": pkg("@x/lib"), "packages/other/package.json": pkg("@x/other", "app")},
			nil, "", "packages/other/src/index.ts", false},
		{"a name that starts alike", nil,
			map[string][]string{"packages/app/a.ts": {"../lib/x"}, "packages/lib/x.ts": nil}, "", "packages/lib2/x.ts", false},
		{"beside a file above", nil,
			map[string][]string{"packages/app/a.ts": {"../../config"}, "config.ts": nil}, "", "other.ts", false},
		{"a package from npm", m{"package.json": ws, "packages/app/package.json": pkg("app", "react"), "packages/lib/package.json": pkg("@x/lib")},
			map[string][]string{"packages/app/a.ts": {"react", "node:fs"}}, "", "packages/lib/src/index.ts", false},
		{"the root's manifest", m{"package.json": `{"name":"root","workspaces":["packages/*"]}`, "packages/app/package.json": pkg("app", "root")},
			nil, "", "scripts/build.ts", false},
		{"out of the repository", nil,
			map[string][]string{"packages/app/a.ts": {"../../../elsewhere/x"}}, "", "elsewhere/x.ts", false},
	} {
		root := t.TempDir()
		for p, content := range tc.disk {
			full := filepath.Join(root, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		dir := tc.dir
		if dir == "" {
			dir = "packages/app"
		}
		lines := func(hash string) string {
			files := []model.File{{Path: tc.changed, Language: "typescript", ContentHash: hash}}
			for p := range tc.disk {
				files = append(files, model.File{Path: p, Language: "json", ContentHash: "same"})
			}
			for p := range tc.imports {
				if p != tc.changed {
					files = append(files, model.File{Path: p, Language: "typescript", ContentHash: "same"})
				}
			}
			p := indexer.Project{Language: indexer.LangTypeScript, Dir: dir}
			return strings.Join((&siblingSources{ts: tsSiblingsOf(root, files, tc.imports)}).lines(p), "\n")
		}
		if got := lines("1") != lines("2"); got != tc.stale {
			t.Errorf("%s: changing %s made the index stale: %v, want %v\n%s", tc.name, tc.changed, got, tc.stale, lines("1"))
		}
	}
}

// TestAProjectThatUsesNothingOutsideKeepsItsKey: its cached index survives the
// upgrade that added siblingSources.
func TestAProjectThatUsesNothingOutsideKeepsItsKey(t *testing.T) {
	files := []model.File{{Path: "a/x.ts", Language: "typescript", ContentHash: "1"}, {Path: "b/x.ts", Language: "typescript", ContentHash: "1"}}
	s := &siblingSources{ts: tsSiblingsOf(t.TempDir(), files, map[string][]string{"a/x.ts": {"./y", "react"}})}
	for _, p := range []indexer.Project{{Language: indexer.LangTypeScript, Dir: "a"}, {Language: indexer.LangTypeScript, Dir: "."}, {Language: indexer.LangPython, Dir: "a"}} {
		if got := s.lines(p); len(got) != 0 {
			t.Errorf("%s: %v", p, got)
		}
	}
	var none *siblingSources
	if got := none.lines(indexer.Project{Language: indexer.LangTypeScript, Dir: "a"}); got != nil {
		t.Errorf("no projects below the root: %v", got)
	}
}

// TestASiblingsSourceRunsTheIndexerAgain is the reuse itself, over the imports
// a real index records: an edit runs the packages that use the file, and no
// other.
func TestASiblingsSourceRunsTheIndexerAgain(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for p, content := range map[string]string{
		"package.json":                 `{"workspaces":["packages/*"]}`,
		"packages/lib/package.json":    `{"name":"@x/lib","main":"src/index.ts"}`,
		"packages/lib/tsconfig.json":   "{}",
		"packages/lib/src/index.ts":    "export function go() {}\n",
		"packages/app/package.json":    `{"name":"app"}`,
		"packages/app/tsconfig.json":   "{}",
		"packages/app/a.ts":            "import { go } from \"@x/lib\";\nexport function run() { go(); }\n",
		"packages/alone/package.json":  `{"name":"alone"}`,
		"packages/alone/tsconfig.json": "{}",
		"packages/alone/a.ts":          "export function alone() {}\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(SCIPCacheEnv, t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "index.db")
	reg, runID, _ := indexTree(t, root, dbPath)
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(),
		Runner: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}}
	ran := func() map[string]bool {
		t.Helper()
		out := RunCompilerIndexers(ctx, reg, runID, opts)
		if out.Err != nil {
			t.Fatal(out.Err)
		}
		got := map[string]bool{}
		for _, s := range out.Steps {
			if s.Skipped != "" {
				t.Fatalf("%+v", s)
			}
			got[path.Base(s.Dir)] = s.Ran
		}
		return got
	}
	if got := ran(); !got["app"] || !got["lib"] || !got["alone"] {
		t.Fatalf("first: %v", got)
	}
	if got := ran(); got["app"] || got["lib"] || got["alone"] {
		t.Fatalf("nothing changed: %v", got)
	}
	if _, err := db.ExecContext(ctx, `UPDATE files SET content_hash = 'two' WHERE path = 'packages/lib/src/index.ts'`); err != nil {
		t.Fatal(err)
	}
	if got := ran(); !got["app"] || !got["lib"] || got["alone"] {
		t.Errorf("lib's source changed: %v, want app and lib to run and alone not to", got)
	}
}

// BenchmarkSiblingSources is, on 100,000 files in 1,000 workspace packages
// that use others, what a pass pays once (read) and what all of its 1,000 steps
// pay together (steps), beside what the rest of their keys costs them.
func BenchmarkSiblingSources(b *testing.B) {
	root := b.TempDir()
	write := func(p, content string) {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	write("package.json", `{"workspaces":["packages/*"]}`)
	files := []model.File{{Path: "package.json", Language: "json"}}
	imports := map[string][]string{}
	for i := range 1000 {
		dir := fmt.Sprintf("packages/p%d", i)
		write(dir+"/package.json", fmt.Sprintf(`{"name":"@x/p%d"}`, i))
		files = append(files, model.File{Path: dir + "/package.json", Language: "json"})
		for j := range 99 {
			f := fmt.Sprintf("%s/src/deep/f%d.ts", dir, j)
			files = append(files, model.File{Path: f, Language: "typescript", ContentHash: strings.Repeat("a", 64)})
			imports[f] = []string{"./f1", "react", "../deep/f2", fmt.Sprintf("@x/p%d", (i+1+j%3)/2)}
		}
	}
	b.Run("read", func(b *testing.B) {
		for b.Loop() {
			tsSiblingsOf(root, files, imports)
		}
	})
	project := func(i int) indexer.Project {
		return indexer.Project{Language: indexer.LangTypeScript, Dir: fmt.Sprintf("packages/p%d", i)}
	}
	s := &siblingSources{ts: tsSiblingsOf(root, files, imports)}
	b.Run("steps", func(b *testing.B) {
		for b.Loop() {
			s.ts.next, s.ts.digests = map[area][]area{}, map[area]string{}
			for i := range 1000 {
				if len(s.lines(project(i))) == 0 {
					b.Fatal("siblings missing")
				}
			}
		}
	})
	b.Run("rest of the key", func(b *testing.B) {
		manifests := memberFiles(files)
		for b.Loop() {
			for i := range 1000 {
				p := project(i)
				cacheKey(root, indexer.Step{Project: p}, "1", "native", files, memberInputLines(root, p, manifests)...)
			}
		}
	})
}
