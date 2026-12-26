package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
)

// The incremental-equals-full differential harness.
//
// Every case is a small repository in one language and one edit. The
// incremental index of the edited tree must hold what a fresh full index of it
// holds: compareOracle compares every core section, which includes each edge as
// (source symbol, target symbol, kind, confidence, evidence) and each symbol by
// its key (path, fqn, position). Each case runs under both incremental engines
// and through both entry points that apply a change:
//
//   - Refresh, the pass `graphlume index` runs. The git hooks run `graphlume
//     auto-index`, which runs the index command; `watch` runs refreshIndex,
//     the same function `index` runs; the MCP server's edit check and its
//     writer lease call Refresh too. One entry point, tested once.
//   - Incremental with one file per step, the MCP edit check's background
//     path (editRefresher.refreshInBackground and step) for a change set
//     larger than one call: a rename's delete and add land in different steps.
//
// The default suite runs every case through Refresh under both engines; the
// stepped path runs under the `slow` build tag (differential_slow_test.go).

// diffCase is one edit to one base tree.
type diffCase struct {
	name string
	ops  []equivOp
	// touch rewrites these files with their own content and a later mtime:
	// a no-op save.
	touch []string
}

// diffLang is one language's base tree and its edits.
type diffLang struct {
	name  string
	base  map[string]string
	cases []diffCase
}

// diffEntry is how a change reaches the index.
type diffEntry string

const (
	entryRefresh diffEntry = "refresh"
	entryStepped diffEntry = "stepped"
)

var tsDiffBase = map[string]string{
	"package.json":       `{"name":"ts-diff","private":true,"workspaces":["packages/*"]}` + "\n",
	"tsconfig.base.json": `{"compilerOptions":{"baseUrl":".","paths":{"@lib/*":["src/lib/*"]}}}` + "\n",
	"tsconfig.json":      `{"extends":"./tsconfig.base.json","include":["src","packages"]}` + "\n",
	"src/lib/util.ts":    "export function helper(): number { return 1; }\nexport function shared(): number { return 10; }\n",
	"src/lib/other.ts":   "export function helper(): number { return 2; }\nexport function shared(): number { return 20; }\n",
	"src/alt/util.ts":    "export function helper(): number { return 3; }\nexport function shared(): number { return 30; }\n",
	"src/lib/index.ts":   "export * from './util';\n",
	"src/app.ts": "import { helper } from './lib';\nimport { shared } from '@lib/util';\nimport { extra } from './extra';\n\n" +
		"export function run(): number {\n  return helper() + shared() + extra();\n}\n",
	"src/b.ts":                      "import { run } from './app';\n\nexport function main(): number {\n  return run();\n}\n",
	"packages/a/package.json":       `{"name":"@ws/a","main":"index.ts"}` + "\n",
	"packages/a/index.ts":           "export function wsHelper(): number { return 5; }\n",
	"packages/c/package.json":       `{"name":"@ws/c","main":"index.ts"}` + "\n",
	"packages/c/index.ts":           "export function wsHelper(): number { return 6; }\n",
	"packages/b/package.json":       `{"name":"@ws/b","main":"index.ts"}` + "\n",
	"packages/b/index.ts":           "import { wsHelper } from '@ws/a';\n\nexport function useWs(): number {\n  return wsHelper();\n}\n",
	"packages/b/tsconfig.json":      `{"extends":"../../tsconfig.json"}` + "\n",
	"packages/b/src/local.ts":       "import { shared } from '@lib/util';\n\nexport function local(): number {\n  return shared();\n}\n",
	"packages/b/src/localCaller.ts": "import { local } from './local';\n\nexport function callLocal(): number {\n  return local();\n}\n",
}

var tsDiff = diffLang{name: "ts", base: tsDiffBase, cases: []diffCase{
	{name: "add", ops: []equivOp{writeOp("src/c.ts", "import { run } from './app';\n\nexport function more(): number {\n  return run() + 1;\n}\n")}},
	{name: "delete", ops: []equivOp{removeOp("src/b.ts")}},
	{name: "rename", ops: []equivOp{renameOp("src/b.ts", "src/b2.ts")}},
	{name: "move-cross-dir", ops: []equivOp{renameOp("src/lib/util.ts", "src/core/util.ts")}},
	{name: "move-callee-and-fix-importer", ops: []equivOp{
		renameOp("src/b.ts", "src/entry/b.ts"),
		writeOp("src/entry/b.ts", "import { run } from '../app';\n\nexport function main(): number {\n  return run();\n}\n"),
	}},
	{name: "noop-save", touch: []string{"src/app.ts", "src/lib/util.ts"}},
	{name: "new-file-imported-by-unchanged", ops: []equivOp{writeOp("src/extra.ts", "export function extra(): number { return 7; }\n")}},
	{name: "barrel-retarget", ops: []equivOp{writeOp("src/lib/index.ts", "export * from './other';\n")}},
	{name: "tsconfig-paths", ops: []equivOp{writeOp("tsconfig.base.json", `{"compilerOptions":{"baseUrl":".","paths":{"@lib/*":["src/alt/*"]}}}`+"\n")}},
	{name: "tsconfig-extends", ops: []equivOp{
		writeOp("tsconfig.alt.json", `{"compilerOptions":{"baseUrl":".","paths":{"@lib/*":["src/alt/*"]}}}`+"\n"),
		writeOp("tsconfig.json", `{"extends":"./tsconfig.alt.json","include":["src","packages"]}`+"\n"),
	}},
	{name: "workspace-package-json", ops: []equivOp{
		writeOp("packages/a/package.json", `{"name":"@ws/a-old","main":"index.ts"}`+"\n"),
		writeOp("packages/c/package.json", `{"name":"@ws/a","main":"index.ts"}`+"\n"),
	}},
	{name: "root-workspaces", ops: []equivOp{writeOp("package.json", `{"name":"ts-diff","private":true,"workspaces":["packages/a"]}`+"\n")}},
}}

var pyDiffBase = map[string]string{
	"pyproject.toml":      "[project]\nname = \"pydiff\"\n",
	"pkg/__init__.py":     "from .b import helper\n",
	"pkg/b.py":            "def helper():\n    return 1\n",
	"pkg/c.py":            "def helper():\n    return 2\n",
	"pkg/app.py":          "from pkg import helper\nfrom pkg.extra import extra\n\n\ndef run():\n    return helper() + extra()\n",
	"pkg/main.py":         "from pkg.app import run\n\n\ndef main():\n    return run()\n",
	"pkg/sub/__init__.py": "",
	"pkg/sub/tool.py":     "from pkg.b import helper\n\n\ndef tool():\n    return helper()\n",
}

var pyDiff = diffLang{name: "python", base: pyDiffBase, cases: []diffCase{
	{name: "add", ops: []equivOp{writeOp("pkg/more.py", "from pkg.app import run\n\n\ndef more():\n    return run()\n")}},
	{name: "delete", ops: []equivOp{removeOp("pkg/main.py")}},
	{name: "rename", ops: []equivOp{renameOp("pkg/c.py", "pkg/d.py")}},
	{name: "move-cross-dir", ops: []equivOp{renameOp("pkg/b.py", "pkg/sub/b.py")}},
	{name: "noop-save", touch: []string{"pkg/app.py", "pkg/__init__.py"}},
	{name: "new-file-imported-by-unchanged", ops: []equivOp{writeOp("pkg/extra.py", "def extra():\n    return 3\n")}},
	{name: "init-reexport", ops: []equivOp{writeOp("pkg/__init__.py", "from .c import helper\n")}},
	{name: "init-reexport-removed", ops: []equivOp{writeOp("pkg/__init__.py", "")}},
}}

var goDiffBase = map[string]string{
	"go.mod":      "module example.com/m\n\ngo 1.22\n",
	"p/t.go":      "package p\n\n// T is the type.\ntype T struct{}\n\n// M is a method.\nfunc (T) M() int { return 1 }\n",
	"p/helper.go": "package p\n\nfunc Helper() int { return T{}.M() }\n",
	"q/q.go":      "package q\n\nimport \"example.com/m/p\"\n\nfunc Q() int { return p.T{}.M() + p.T{}.N() + p.Helper() }\n",
	"r/r.go":      "package r\n\nimport \"example.com/m/q\"\n\nfunc R() int { return q.Q() }\n",
	"lib/go.mod":  "module example.com/lib\n\ngo 1.22\n",
	"lib/l.go":    "package lib\n\nfunc L() int { return 4 }\n",
	"s/s.go":      "package s\n\nimport \"example.com/lib\"\n\nfunc S() int { return lib.L() }\n",
}

var goDiff = diffLang{name: "go", base: goDiffBase, cases: []diffCase{
	{name: "add", ops: []equivOp{writeOp("q/more.go", "package q\n\nfunc More() int { return Q() + 1 }\n")}},
	{name: "delete", ops: []equivOp{removeOp("p/helper.go")}},
	{name: "rename", ops: []equivOp{renameOp("p/helper.go", "p/helpers.go")}},
	{name: "move-cross-dir", ops: []equivOp{renameOp("p/helper.go", "q/helper.go")}},
	{name: "noop-save", touch: []string{"p/t.go", "q/q.go"}},
	{name: "method-in-second-file", ops: []equivOp{writeOp("p/t2.go", "package p\n\n// N is a second method.\nfunc (T) N() int { return 2 }\n")}},
	{name: "go-mod-module-path", ops: []equivOp{writeOp("go.mod", "module example.com/renamed\n\ngo 1.22\n")}},
	{name: "go-work", ops: []equivOp{writeOp("go.work", "go 1.22\n\nuse (\n\t.\n\t./lib\n)\n")}},
}}

var cmakeDiffBase = map[string]string{
	"CMakeLists.txt":      "include(cmake/helpers.cmake)\nadd_subdirectory(src)\n",
	"cmake/helpers.cmake": "function(add_part name)\nendfunction()\n",
	"cmake/other.cmake":   "function(add_part name)\nendfunction()\n",
	"src/CMakeLists.txt":  "add_part(core)\n",
}

// What the top-level file includes decides what a directory below it calls.
var cmakeDiff = diffLang{name: "cmake", base: cmakeDiffBase, cases: []diffCase{
	{name: "include-other", ops: []equivOp{writeOp("CMakeLists.txt", "include(cmake/other.cmake)\nadd_subdirectory(src)\n")}},
	{name: "include-removed", ops: []equivOp{writeOp("CMakeLists.txt", "add_subdirectory(src)\n")}},
	{name: "delete", ops: []equivOp{removeOp("CMakeLists.txt")}},
	{name: "noop-save", touch: []string{"CMakeLists.txt", "src/CMakeLists.txt"}},
}}

var javaDiffBase = map[string]string{
	"pom.xml":                         "<project></project>\n",
	"src/main/java/com/x/Util.java":   "package com.x;\n\npublic class Util {\n    public static int help() { return 1; }\n}\n",
	"src/main/java/com/x/Svc.java":    "package com.x;\n\nimport com.y.Extra;\n\npublic class Svc {\n    public int go() { return Util.help() + Extra.more(); }\n}\n",
	"src/main/java/com/x/Main.java":   "package com.x;\n\npublic class Main {\n    public int main() { return new Svc().go(); }\n}\n",
	"src/main/java/com/z/Other.java":  "package com.z;\n\nimport com.x.Util;\n\npublic class Other {\n    public int o() { return Util.help(); }\n}\n",
	"src/main/java/com/z/Helper.java": "package com.z;\n\npublic class Helper {\n    public static int help() { return 2; }\n}\n",
}

var javaDiff = diffLang{name: "java", base: javaDiffBase, cases: []diffCase{
	{name: "add", ops: []equivOp{writeOp("src/main/java/com/x/More.java", "package com.x;\n\npublic class More {\n    public int m() { return new Svc().go(); }\n}\n")}},
	{name: "delete", ops: []equivOp{removeOp("src/main/java/com/x/Util.java")}},
	{name: "rename", ops: []equivOp{renameOp("src/main/java/com/x/Main.java", "src/main/java/com/x/App.java")}},
	{name: "move-cross-dir", ops: []equivOp{
		removeOp("src/main/java/com/x/Util.java"),
		writeOp("src/main/java/com/w/Util.java", "package com.w;\n\npublic class Util {\n    public static int help() { return 1; }\n}\n"),
	}},
	{name: "noop-save", touch: []string{"src/main/java/com/x/Svc.java"}},
	{name: "new-file-imported-by-unchanged", ops: []equivOp{writeOp("src/main/java/com/y/Extra.java", "package com.y;\n\npublic class Extra {\n    public static int more() { return 3; }\n}\n")}},
}}

var rustDiffBase = map[string]string{
	"Cargo.toml":    "[package]\nname = \"rdiff\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
	"src/lib.rs":    "pub mod a;\npub mod b;\npub mod c;\npub mod extra;\n",
	"src/a.rs":      "pub fn helper() -> i32 {\n    1\n}\n",
	"src/b.rs":      "use crate::a::helper;\nuse crate::extra::extra;\n\npub fn run() -> i32 {\n    helper() + extra()\n}\n",
	"src/c.rs":      "use crate::b::run;\n\npub fn main_like() -> i32 {\n    run()\n}\n",
	"src/util/x.rs": "pub fn helper() -> i32 {\n    2\n}\n",
}

var rustDiff = diffLang{name: "rust", base: rustDiffBase, cases: []diffCase{
	{name: "add", ops: []equivOp{writeOp("src/d.rs", "use crate::b::run;\n\npub fn more() -> i32 {\n    run() + 1\n}\n")}},
	{name: "delete", ops: []equivOp{removeOp("src/c.rs")}},
	{name: "rename", ops: []equivOp{renameOp("src/c.rs", "src/c2.rs")}},
	{name: "move-cross-dir", ops: []equivOp{renameOp("src/a.rs", "src/util/a.rs")}},
	{name: "noop-save", touch: []string{"src/b.rs"}},
	{name: "new-file-imported-by-unchanged", ops: []equivOp{writeOp("src/extra.rs", "pub fn extra() -> i32 {\n    3\n}\n")}},
}}

var phpDiffBase = map[string]string{
	"composer.json":       `{"autoload":{"psr-4":{"App\\":"src/"}}}` + "\n",
	"src/Util/Helper.php": "<?php\nnamespace App\\Util;\n\nclass Helper {\n    public static function help(): int { return 1; }\n}\n",
	"lib/Util/Helper.php": "<?php\nnamespace App\\Util;\n\nclass Helper {\n    public static function help(): int { return 2; }\n}\n",
	"src/Svc.php":         "<?php\nnamespace App;\n\nuse App\\Util\\Helper;\n\nclass Svc {\n    public function go(): int { return Helper::help(); }\n}\n",
	"src/Main.php":        "<?php\nnamespace App;\n\nclass Main {\n    public function main(): int { return (new Svc())->go(); }\n}\n",
}

var phpDiff = diffLang{name: "php", base: phpDiffBase, cases: []diffCase{
	{name: "composer-psr4", ops: []equivOp{writeOp("composer.json", `{"autoload":{"psr-4":{"App\\":"lib/"}}}`+"\n")}},
	{name: "composer-psr4-two-roots", ops: []equivOp{writeOp("composer.json", `{"autoload":{"psr-4":{"App\\":["lib/","src/"]}}}`+"\n")}},
}}

// diffLangs is every language the harness covers.
var diffLangs = []diffLang{tsDiff, pyDiff, goDiff, javaDiff, rustDiff, phpDiff, cmakeDiff}

// diffApply turns h's tree from base into the case's edited tree on disk, the
// way an editor or git leaves it: a rename is a rename, a touch rewrites the
// same bytes with a later mtime.
func diffApply(t testing.TB, h *harness, base map[string]string, c diffCase) map[string]string {
	t.Helper()
	cur := map[string]string{}
	for k, v := range base {
		cur[k] = v
	}
	for _, op := range c.ops {
		switch {
		case op.write != "":
			h.write(op.write, op.body)
			cur[op.write] = op.body
		case op.renameTo != "":
			h.rename(op.remove, op.renameTo)
			cur[op.renameTo] = cur[op.remove]
			delete(cur, op.remove)
		default:
			h.remove(op.remove)
			delete(cur, op.remove)
		}
	}
	later := time.Now().Add(2 * time.Second)
	for _, p := range c.touch {
		abs := filepath.Join(h.root, filepath.FromSlash(p))
		if err := os.WriteFile(abs, []byte(cur[p]), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(abs, later, later); err != nil {
			t.Fatal(err)
		}
	}
	return cur
}

// diffFull indexes tree from scratch and resolves it as `graphlume index`
// then `graphlume resolve` do on a first build: the repository root is given,
// so the tsconfig, workspace and composer files are read for import aliases,
// and Go packages are type-checked (oracleFull's typed tier).
func diffFull(t testing.TB, tree map[string]string) *harness {
	t.Helper()
	return oracleFull(t, tree, true)
}

// diffIncremental brings h up to date through entry under engine, with the
// repository root given as every production caller gives it.
func diffIncremental(t testing.TB, h *harness, entry diffEntry, engine Engine) {
	t.Helper()
	ctx := context.Background()
	switch entry {
	case entryRefresh:
		stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, Root: h.root, Engine: engine})
		if err != nil {
			t.Fatal(err)
		}
		if stats.Remaining != 0 {
			t.Fatalf("refresh left %d files", stats.Remaining)
		}
	case entryStepped:
		// editRefresher.refreshInBackground: the changed files one step at a
		// time, then the touched ones, each step as editRefresher.step runs it.
		changes, err := DiffWith(ctx, h.reg, h.runID, h.walker, harnessBuild, DiffOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var steps [][]FileChange
		var touched []FileChange
		for _, ch := range changes {
			switch {
			case ch.Kind != ChangeSame:
				steps = append(steps, []FileChange{ch})
			case ch.Touched:
				touched = append(touched, ch)
			}
		}
		if len(touched) > 0 {
			steps = append(steps, touched)
		}
		for _, batch := range steps {
			stats, err := Incremental(ctx, h.reg, h.runID, h.walker, batch, IncrementalOptions{Resolve: true, Root: h.root, Engine: engine})
			if err != nil {
				t.Fatal(err)
			}
			if stats.Added+stats.Modified+stats.Deleted > 0 {
				if err := h.reg.RefreshRunHealth(ctx, h.runID); err != nil {
					t.Fatal(err)
				}
				if err := h.reg.RefreshRunStats(ctx, h.runID); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := h.reg.MarkUpdated(ctx, h.runID, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown entry %q", entry)
	}
}

// runDiffCase indexes lang's base tree, applies c, brings the index up to date
// through entry under engine, and compares it with a full index of the edited
// tree.
func runDiffCase(t *testing.T, lang diffLang, c diffCase, entry diffEntry, engine Engine) {
	t.Helper()
	inc := diffFull(t, lang.base)
	edited := diffApply(t, inc, lang.base, c)
	diffIncremental(t, inc, entry, engine)
	full := diffFull(t, edited)
	key := fmt.Sprintf("differential/%s/%s/%s/%s", lang.name, c.name, entry, engine)
	compareOracle(t, key, inc, full, registry.OracleOptions{})
}

// TestDifferentialFixturesHaveEdges keeps the harness honest: a base tree
// with no edges would compare equal whatever the incremental pass did.
func TestDifferentialFixturesHaveEdges(t *testing.T) {
	for _, lang := range diffLangs {
		t.Run(lang.name, func(t *testing.T) {
			h := diffFull(t, lang.base)
			res := h.oracle(registry.OracleOptions{})
			if res.Rows["edges"] == 0 {
				t.Fatalf("the %s base tree has no edges", lang.name)
			}
			if res.Rows["symbols"] == 0 {
				t.Fatalf("the %s base tree has no symbols", lang.name)
			}
		})
	}
}

// TestDifferentialIncrementalEqualsFull runs every case through Refresh under
// both engines. -short keeps the first case of each language.
func TestDifferentialIncrementalEqualsFull(t *testing.T) {
	for _, lang := range diffLangs {
		cases := lang.cases
		if testing.Short() {
			cases = cases[:1]
		}
		for _, c := range cases {
			for _, engine := range []Engine{EngineV1, EngineV2} {
				t.Run(lang.name+"/"+c.name+"/"+string(engine), func(t *testing.T) {
					t.Parallel()
					runDiffCase(t, lang, c, entryRefresh, engine)
				})
			}
		}
	}
}
