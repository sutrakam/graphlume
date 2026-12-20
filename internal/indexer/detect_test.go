package indexer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

func TestDetectSingleLanguage(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name:  "go module",
			files: map[string]string{"go.mod": "module x\n", "main.go": "package main"},
			want:  []string{"go:."},
		},
		{
			name:  "maven",
			files: map[string]string{"pom.xml": "<project/>"},
			want:  []string{"java:."},
		},
		{
			name:  "gradle kotlin dsl",
			files: map[string]string{"build.gradle.kts": ""},
			want:  []string{"java:."},
		},
		{
			name:  "typescript",
			files: map[string]string{"tsconfig.json": "{}", "package.json": "{}"},
			want:  []string{"typescript:."},
		},
		{
			name:  "python",
			files: map[string]string{"pyproject.toml": "", "requirements.txt": "", "app.py": ""},
			want:  []string{"python:."},
		},
		{
			name:  "csharp csproj",
			files: map[string]string{"App.csproj": "<Project/>"},
			want:  []string{"csharp:."},
		},
		{
			name:  "csharp sln",
			files: map[string]string{"Solution.sln": "", "src/Program.cs": ""},
			want:  []string{"csharp:."},
		},
		{
			// A solution names projects in any language; a C++ one is not C#.
			name:  "sln without csharp",
			files: map[string]string{"Solution.sln": "", "main.cpp": ""},
			want:  []string{},
		},
		{
			name:  "ruby gemfile",
			files: map[string]string{"Gemfile": "source 'https://rubygems.org'\n", "app.rb": "def foo; end"},
			want:  []string{"ruby:."},
		},
		{
			name:  "ruby gemspec",
			files: map[string]string{"mygem.gemspec": "Gem::Specification.new do |s|; end"},
			want:  []string{"ruby:."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Detect(context.Background(), writeRepo(t, tc.files))
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			if !reflect.DeepEqual(projectDirs(got), tc.want) {
				t.Fatalf("got %v, want %v", projectDirs(got), tc.want)
			}
		})
	}
}

// TestSettingsGradleMarker: a settings.gradle(.kts) file alone marks a Gradle
// build root, the same way build.gradle(.kts) does, so a multi-project build
// whose root has no build script is still detected as Java.
func TestSettingsGradleMarker(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name:  "settings.gradle alone",
			files: map[string]string{"settings.gradle": "rootProject.name = 'app'\n"},
			want:  []string{"java:."},
		},
		{
			name:  "settings.gradle.kts alone",
			files: map[string]string{"settings.gradle.kts": "rootProject.name = \"app\"\n"},
			want:  []string{"java:."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Detect(context.Background(), writeRepo(t, tc.files))
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			if !reflect.DeepEqual(projectDirs(got), tc.want) {
				t.Fatalf("got %v, want %v", projectDirs(got), tc.want)
			}
		})
	}
}

// TestSlnxAccepted: the XML-based .slnx solution format is a C# marker exactly
// like .sln, and a .slnx that names only non-C# sources is not C#.
func TestSlnxAccepted(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name:  "slnx with csharp sources",
			files: map[string]string{"Solution.slnx": "<Solution/>", "src/Program.cs": ""},
			want:  []string{"csharp:."},
		},
		{
			name:  "slnx without csharp",
			files: map[string]string{"Solution.slnx": "<Solution/>", "main.cpp": ""},
			want:  []string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Detect(context.Background(), writeRepo(t, tc.files))
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			if !reflect.DeepEqual(projectDirs(got), tc.want) {
				t.Fatalf("got %v, want %v", projectDirs(got), tc.want)
			}
		})
	}
}

// TestDetectMonorepo is the case the plan shape exists for: several projects,
// each with its own sub-root, in one repository.
func TestDetectMonorepo(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"go.mod":                     "module x",
		"services/api/pom.xml":       "<project/>",
		"services/web/package.json":  "{}",
		"services/web/tsconfig.json": "{}",
		"tools/scripts/setup.py":     "",
		// Both a Node and a Python project in one directory is genuinely two
		// projects and must produce two steps.
		"tools/mixed/package.json":   "{}",
		"tools/mixed/index.js":       "",
		"tools/mixed/pyproject.toml": "",
		"tools/mixed/run.py":         "",
		// Must not be detected: build output and dependencies.
		"node_modules/left-pad/package.json": "{}",
		"services/api/target/pom.xml":        "<project/>",
		"web/dist/package.json":              "{}",
		".git/config":                        "",
		// Must not be detected: sample projects kept for tests.
		"fixtures/langs/groovy/build.gradle":   "",
		"web/__fixtures__/broken/package.json": "{}",
	})

	got, err := Detect(context.Background(), root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	want := []string{
		"go:.",
		"java:services/api",
		"typescript:services/web",
		"python:tools/mixed",
		"typescript:tools/mixed",
		"python:tools/scripts",
	}
	if !reflect.DeepEqual(projectDirs(got), want) {
		t.Fatalf("got %v\nwant %v", projectDirs(got), want)
	}

	// Markers are evidence and must be reported, sorted, for `indexers list`.
	for _, p := range got {
		if p.Dir == "services/web" {
			if !reflect.DeepEqual(p.Markers, []string{"package.json", "tsconfig.json"}) {
				t.Fatalf("markers = %v", p.Markers)
			}
		}
	}
}

func TestDetectEmptyRepo(t *testing.T) {
	got, err := Detect(context.Background(), writeRepo(t, map[string]string{"README.md": "hi", "src/lib.rs": ""}))
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no projects, got %v", projectDirs(got))
	}
}

func TestDetectIsDeterministic(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"a/go.mod": "module a", "b/package.json": "{}", "c/pom.xml": "", "d/setup.py": "",
	})
	first, err := Detect(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		next, err := Detect(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(projectDirs(first), projectDirs(next)) {
			t.Fatalf("iteration %d differs: %v vs %v", i, projectDirs(first), projectDirs(next))
		}
	}
}

// TestDetectDoesNotFollowSymlinks guards against a repository committing a
// symlink to somewhere with marker files in it. Walking it would attribute
// another project's — or the machine's — files to this repository.
func TestDetectDoesNotFollowSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs elevation on Windows")
	}
	outside := writeRepo(t, map[string]string{"pom.xml": "<project/>"})
	root := writeRepo(t, map[string]string{"README.md": ""})
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "pom.xml"), filepath.Join(root, "pom.xml")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	got, err := Detect(context.Background(), root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("symlinked markers were detected: %v", projectDirs(got))
	}
}

func TestDetectRejectsNonDirectory(t *testing.T) {
	root := writeRepo(t, map[string]string{"go.mod": ""})
	if _, err := Detect(context.Background(), filepath.Join(root, "go.mod")); err == nil {
		t.Fatal("expected an error for a file as repository root")
	}
	if _, err := Detect(context.Background(), filepath.Join(root, "does-not-exist")); err == nil {
		t.Fatal("expected an error for a missing repository root")
	}
}

func TestSanitizeRelRefusesEscapes(t *testing.T) {
	for _, bad := range []string{"../etc", "a/../../b", "/abs", "-flag", "a/-flag/b", "a/../b", "./a"} {
		if _, err := sanitizeRel(bad); err == nil {
			t.Errorf("sanitizeRel(%q) accepted an unsafe path", bad)
		}
	}
	for _, ok := range []string{"", ".", "a", "services/api", "a/b/c"} {
		if _, err := sanitizeRel(ok); err != nil {
			t.Errorf("sanitizeRel(%q) = %v, want accepted", ok, err)
		}
	}
}

// TestSlugForIsPathSafe covers the one repository-derived string that becomes a
// file name. The output directory is the only place this package writes, and a
// traversal here would be a write outside it.
func TestSlugForIsPathSafe(t *testing.T) {
	p := Project{Language: LangGo, Dir: "a/../../b c/d$(whoami)"}
	slug := slugFor(p)
	if filepath.Base(slug) != slug {
		t.Fatalf("slug %q is not a single path element", slug)
	}
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			t.Fatalf("slug %q contains %q", slug, r)
		}
	}
}

// A bare package.json with no JavaScript or TypeScript beneath it is not a
// TypeScript project: scip-typescript would index nothing and report a failure.
func TestBarePackageJSONWithoutSourcesIsNotAProject(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"e2e/package.json": "{}",
		"e2e/specs/a.txt":  "",
		"app/package.json": "{}",
		"app/src/index.ts": "",
	})
	got, err := Detect(context.Background(), root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	var dirs []string
	for _, p := range got {
		dirs = append(dirs, string(p.Language)+":"+p.Dir)
	}
	want := []string{"typescript:app"}
	if fmt.Sprint(dirs) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", dirs, want)
	}
}

// A bare package.json at the repository root where all TypeScript/JavaScript sources
// belong to nested subprojects is not a project: scip-typescript would index nothing at root.
func TestBareRootPackageJSONWithSourcesInSubprojectsIsSkipped(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"package.json":      `{"name": "root", "devDependencies": {"tool": "1.0.0"}}`,
		"sub/package.json":  `{"name": "sub"}`,
		"sub/src/index.ts":  "export const x = 1;",
		"crates/Cargo.toml": `[workspace]`,
		"crates/src/lib.rs": "pub fn hello() {}",
	})
	got, err := Detect(context.Background(), root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	var dirs []string
	for _, p := range got {
		dirs = append(dirs, string(p.Language)+":"+p.Dir)
	}
	// "typescript:sub" and "rust:crates" are projects; root "." must NOT be a typescript project.
	want := []string{"rust:crates", "typescript:sub"}
	if fmt.Sprint(dirs) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", dirs, want)
	}
}

// Module-format JavaScript and TypeScript (.mjs, .cjs, .mts, .cts) is program
// input for scip-typescript, so a bare package.json next to such files is a
// real project.
func TestESMExtensionsDetected(t *testing.T) {
	for _, ext := range []string{".mjs", ".cjs", ".mts", ".cts"} {
		t.Run(ext, func(t *testing.T) {
			root := writeRepo(t, map[string]string{
				"pkg/package.json":    "{}",
				"pkg/src/index" + ext: "export {};",
			})
			got, err := Detect(context.Background(), root)
			if err != nil {
				t.Fatalf("Detect: %v", err)
			}
			var dirs []string
			for _, p := range got {
				dirs = append(dirs, string(p.Language)+":"+p.Dir)
			}
			want := []string{"typescript:pkg"}
			if fmt.Sprint(dirs) != fmt.Sprint(want) {
				t.Fatalf("got %v, want %v", dirs, want)
			}
		})
	}
}

// A Python marker with no Python source beneath it is not a project:
// scip-python run there indexes nothing, and the plan must not call it ready.
// A notebook or a stub counts as Python source.
func TestPythonMarkerWithoutSourcesIsNotAProject(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"docs/requirements.txt":   "sphinx\n",
		"docs/index.rst":          "",
		"app/pyproject.toml":      "",
		"app/src/app/__init__.py": "",
		"nb/requirements.txt":     "",
		"nb/analysis.ipynb":       "{}",
		"stubs/setup.cfg":         "",
		"stubs/pkg/__init__.pyi":  "",
	})
	got, err := Detect(context.Background(), root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	want := []string{"python:app", "python:nb", "python:stubs"}
	if !reflect.DeepEqual(projectDirs(got), want) {
		t.Fatalf("got %v, want %v", projectDirs(got), want)
	}
}

// A C tree built by a plain Makefile (redis: src/*.c beside a root Makefile,
// with a CMake library under deps/) is planned as one C/C++ project at the
// Makefile, blocked until a compile_commands.json exists, and the CMake tree
// beneath it folds into it. A Makefile with no C or C++ source beneath it (a
// Go repository's task runner) is not a C project, and neither is one whose
// C sources all belong to a CMake project of their own.
func TestMakefileBuiltCIsPlanned(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"Makefile":                    "all:\n",
		"src/Makefile":                "all:\n",
		"src/server.c":                "",
		"src/server.h":                "",
		"deps/hiredis/CMakeLists.txt": "",
		"deps/hiredis/hiredis.c":      "",
	})
	got, err := Detect(context.Background(), root)
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if want := []string{"cpp:."}; !reflect.DeepEqual(projectDirs(got), want) {
		t.Fatalf("got %v, want %v", projectDirs(got), want)
	}
	if !reflect.DeepEqual(got[0].Markers, []string{"Makefile"}) {
		t.Fatalf("markers = %v", got[0].Markers)
	}

	for name, files := range map[string]map[string]string{
		"go task runner":   {"Makefile": "", "go.mod": "module x", "main.go": ""},
		"cmake wrapper":    {"Makefile": "", "lib/CMakeLists.txt": "", "lib/a.c": ""},
		"makefile no code": {"docs/Makefile": "", "docs/index.rst": "", "tools/x.c": ""},
	} {
		got, err := Detect(context.Background(), writeRepo(t, files))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, p := range got {
			if p.Language == LangCPP && p.hasMarker("Makefile") {
				t.Errorf("%s: a Makefile project was planned: %v", name, projectDirs(got))
			}
		}
	}
}

// The Makefile-built tree reaches the plan as a blocked scip-clang step whose
// reason is the missing compilation database; planning runs nothing.
func TestMakefileBuiltCPlanIsBlockedNotRun(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	root := writeRepo(t, map[string]string{"Makefile": "all:\n", "src/server.c": ""})
	r := newFakeRunner("scip-clang")
	audit := &MemoryAudit{}
	plan, err := NewPlanWith(context.Background(), root, testConfig(root, config.AccuracyAuto), Options{Runner: r, Audit: audit})
	if err != nil {
		t.Fatalf("NewPlanWith: %v", err)
	}
	if len(plan.Steps) != 1 || plan.Steps[0].Project.Language != LangCPP || !plan.Steps[0].Blocked ||
		!strings.Contains(plan.Steps[0].Reason, "compile_commands.json") {
		t.Fatalf("steps = %+v", plan.Steps)
	}
	for _, rec := range audit.Records() {
		if strings.Contains(strings.Join(rec.Result.Argv, " "), "make") {
			t.Fatalf("planning ran %v", rec.Result.Argv)
		}
	}
}
