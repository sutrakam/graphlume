package pipeline

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

func writeSiblings(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, content := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestASiblingProjectsSourceMakesTheIndexStale is
// TestASiblingPackagesSourceMakesTheIndexStale for the other languages: the
// lines of the project at app move with a source outside it exactly when the
// project uses it.
func TestASiblingProjectsSourceMakesTheIndexStale(t *testing.T) {
	t.Parallel()
	type m = map[string]string
	langOf := map[string]string{".py": "python", ".rs": "rust", ".cs": "csharp", ".fs": "fsharp", ".java": "java", ".kt": "kotlin"}
	const crate = "[package]\nname = %\n"
	cargo := func(name, deps string) string {
		return strings.Replace(crate, "%", `"`+name+`"`, 1) + "[dependencies]\n" + deps
	}
	for _, tc := range []struct {
		name    string
		lang    indexer.Language
		disk    m
		imports map[string][]string
		sources []string // indexed besides changed and the files that import
		changed string
		stale   bool
	}{
		{"python, project beside", indexer.LangPython, m{"lib/pyproject.toml": ""},
			map[string][]string{"app/main.py": {"shared.pick"}}, []string{"lib/src/shared/__init__.py", "lib/src/shared/pick.py"}, "lib/other.py", true},
		{"python, from a package import a module", indexer.LangPython, m{"core/pyproject.toml": ""},
			map[string][]string{"app/acme/app.py": {"acme", "acme.core"}}, []string{"core/acme/core/x.py"}, "core/acme/core/__init__.py", true},
		{"python, no project file", indexer.LangPython, nil,
			map[string][]string{"app/main.py": {"shared"}}, []string{"lib/shared/__init__.py"}, "lib/shared/deep/a.py", true},
		{"python, one module", indexer.LangPython, nil,
			map[string][]string{"app/main.py": {"helper"}}, nil, "lib/helper.py", true},
		{"python, through another", indexer.LangPython, m{"lib/setup.py": "", "core/setup.py": ""},
			map[string][]string{"app/main.py": {"shared"}, "lib/shared.py": {"base"}}, nil, "core/base.py", true},
		{"python, relative", indexer.LangPython, nil,
			map[string][]string{"app/main.py": {"..lib.util"}}, nil, "lib/util.py", true},
		{"python, its own module of that name", indexer.LangPython, m{"lib/pyproject.toml": ""},
			map[string][]string{"app/main.py": {"utils"}}, []string{"app/utils.py"}, "lib/utils.py", false},
		{"python, a module inside a package", indexer.LangPython, m{"lib/pyproject.toml": ""},
			map[string][]string{"app/main.py": {"json"}}, []string{"lib/shared/__init__.py"}, "lib/shared/json.py", false},
		{"python, not imported", indexer.LangPython, m{"lib/pyproject.toml": ""},
			map[string][]string{"app/main.py": {"os.path", "requests"}}, nil, "lib/shared.py", false},

		{"rust, path", indexer.LangRust, m{"app/Cargo.toml": cargo("app", `lib = { path = "../lib" }`), "lib/Cargo.toml": cargo("lib", "")}, nil, nil, "lib/src/lib.rs", true},
		{"rust, through another", indexer.LangRust, m{"app/Cargo.toml": cargo("app", `lib = { path = "../lib" }`), "lib/Cargo.toml": cargo("lib", `core = { path = "../core" }`), "core/Cargo.toml": cargo("core", "")}, nil, nil, "core/src/lib.rs", true},
		{"rust, unused", indexer.LangRust, m{"app/Cargo.toml": cargo("app", `serde = "1"`), "lib/Cargo.toml": cargo("lib", "")}, nil, nil, "lib/src/lib.rs", false},

		{"c#, project reference", indexer.LangCSharp, m{"app/App.csproj": `<Project><ItemGroup><ProjectReference Include="..\Core\Core.csproj" /></ItemGroup></Project>`, "Core/Core.csproj": "<Project/>"}, nil, nil, "Core/A.cs", true},
		{"c#, through another", indexer.LangCSharp, m{"app/App.csproj": `<ProjectReference Include="../Core/Core.csproj"/>`, "Core/Core.csproj": `<ProjectReference Include="../Base/Base.csproj"/>`, "Base/Base.csproj": ""}, nil, nil, "Base/A.cs", true},
		{"c#, by a property", indexer.LangCSharp, m{"app/App.csproj": `<ProjectReference Include="$(SolutionDir)src\Core\Core.csproj" />`, "src/Core/Core.csproj": ""}, nil, nil, "src/Core/A.cs", true},
		{"c#, linked files", indexer.LangCSharp, m{"app/App.csproj": `<Compile Include="..\Shared\**\*.cs" Link="x" />`}, nil, nil, "Shared/deep/A.cs", true},
		{"c#, one linked file", indexer.LangCSharp, m{"app/App.csproj": `<Compile Include="..\Shared\A.cs" />`}, nil, []string{"Shared/B.cs"}, "Shared/A.cs", true},
		{"c#, beside a linked file", indexer.LangCSharp, m{"app/App.csproj": `<Compile Include="..\Shared\A.cs" />`}, nil, []string{"Shared/A.cs"}, "Shared/B.cs", false},
		{"c#, shared project", indexer.LangCSharp, m{"app/App.csproj": `<Import Project="..\Shared\Shared.projitems" Label="Shared" />`}, nil, nil, "Shared/A.cs", true},
		{"c#, properties above", indexer.LangCSharp, m{"app/App.csproj": "", "Directory.Build.props": `<ProjectReference Include="$(MSBuildThisFileDirectory)Core/Core.csproj" />`, "Core/Core.csproj": ""}, nil, nil, "Core/A.cs", true},
		{"c#, solution outside its directory", indexer.LangCSharp, m{"app/App.sln": `Project("{X}") = "Core", "..\Core\Core.csproj", "{Y}"`, "Core/Core.csproj": ""}, nil, nil, "Core/A.cs", true},
		{"c#, f# reference", indexer.LangCSharp, m{"app/App.csproj": `<ProjectReference Include="..\Core\Core.fsproj" />`, "Core/Core.fsproj": ""}, nil, nil, "Core/A.fs", true},
		{"c#, unused", indexer.LangCSharp, m{"app/App.csproj": "<Project/>", "Core/Core.csproj": `<ProjectReference Include="../app/App.csproj"/>`}, nil, nil, "Core/A.cs", false},

		{"gradle", indexer.LangJava, m{"settings.gradle": "", "app/build.gradle": `implementation project(':libs:core')`, "libs/core/build.gradle": ""}, nil, nil, "libs/core/src/A.java", true},
		{"gradle, nested build", indexer.LangJava, m{"app/settings.gradle.kts": "", "app/build.gradle.kts": `implementation(project(":core")); includeBuild("../tools")`}, nil, []string{"app/core/A.java"}, "tools/src/A.java", true},
		{"gradle, name not written out", indexer.LangJava, m{"settings.gradle": "", "app/build.gradle": `implementation project(projectName)`}, nil, nil, "other/A.java", true},
		{"gradle, typed accessor", indexer.LangJava, m{"settings.gradle.kts": "", "app/build.gradle.kts": `implementation(projects.libs.core)`}, nil, nil, "libs/core/A.kt", true},
		{"gradle, unused", indexer.LangJava, m{"settings.gradle": "", "app/build.gradle": `implementation project(':core')`, "core/build.gradle": ""}, nil, []string{"core/B.java"}, "other/A.java", false},
	} {
		root := t.TempDir()
		writeSiblings(t, root, tc.disk)
		lines := func(hash string) string {
			files := []model.File{{Path: tc.changed, Language: langOf[path.Ext(tc.changed)], ContentHash: hash}}
			for p := range tc.disk {
				files = append(files, model.File{Path: p, ContentHash: "same"})
			}
			src := slices.Clone(tc.sources)
			for p := range tc.imports {
				src = append(src, p)
			}
			for _, p := range src {
				if p != tc.changed {
					files = append(files, model.File{Path: p, Language: langOf[path.Ext(p)], ContentHash: "same"})
				}
			}
			s := &siblingSources{}
			if tc.lang == indexer.LangPython {
				s.py = pySiblingsOf(files, tc.imports)
			} else {
				s.manifests = map[indexer.Language]*manifestSiblings{tc.lang: manifestSiblingsOf(root, tc.lang, files)}
			}
			return strings.Join(s.lines(indexer.Project{Language: tc.lang, Dir: "app"}), "\n")
		}
		if got := lines("1") != lines("2"); got != tc.stale {
			t.Errorf("%s: changing %s made the index stale: %v, want %v\n%s", tc.name, tc.changed, got, tc.stale, lines("1"))
		}
	}
}

// TestAnInstalledSiblingMakesAMavenIndexStale: a module built on its own takes
// the one beside it from the local repository, so its key moves when that is
// installed again and not when its source is edited.
func TestAnInstalledSiblingMakesAMavenIndexStale(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := t.TempDir()
	disk := map[string]string{
		"web/pom.xml":  `<project><parent><groupId>com.acme</groupId></parent><artifactId>web</artifactId><dependencies><dependency><groupId>com.acme</groupId><artifactId>core</artifactId></dependency></dependencies></project>`,
		"core/pom.xml": `<project><parent><groupId>com.acme</groupId></parent><artifactId>core</artifactId></project>`,
	}
	writeSiblings(t, root, disk)
	p := indexer.Project{Language: indexer.LangJava, Dir: "web", Markers: []string{"pom.xml"}}
	key := func(hash string) string {
		files := []model.File{{Path: "web/pom.xml"}, {Path: "core/pom.xml"}, {Path: "core/A.java", Language: "java", ContentHash: hash}}
		s := &siblingSources{manifests: map[indexer.Language]*manifestSiblings{indexer.LangJava: manifestSiblingsOf(root, indexer.LangJava, files)}}
		if len(s.lines(p)) != 1 {
			t.Fatalf("an index built elsewhere from other sources would be adopted: %v", s.lines(p))
		}
		return strings.Join(s.keyLines(p, s.lines(p)), "\n")
	}
	if got := key("1"); got != "" {
		t.Errorf("nothing installed: %q", got)
	}
	jar := filepath.Join(home, ".m2/repository/com/acme/core/1-SNAPSHOT/core-1-SNAPSHOT.jar")
	writeSiblings(t, home, map[string]string{".m2/repository/com/acme/core/1-SNAPSHOT/core-1-SNAPSHOT.jar": "a"})
	before := key("1")
	if before == "" || key("2") != before {
		t.Errorf("the key follows the source and not the installed jar: %q, %q", before, key("2"))
	}
	if err := os.Chtimes(jar, time.Time{}, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if key("1") == before {
		t.Error("the module was installed again and the index is not stale")
	}
	writeSiblings(t, home, map[string]string{".m2/settings.xml": "<settings><localRepository>${user.home}/elsewhere</localRepository></settings>"})
	if got := key("1"); got != "" {
		t.Errorf("the repository settings.xml names was not used: %q", got)
	}
}

// TestASiblingProjectsSourceRunsTheIndexerAgain is the reuse itself, over
// the imports a real index records.
func TestASiblingProjectsSourceRunsTheIndexerAgain(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeSiblings(t, root, map[string]string{
		"py/app/pyproject.toml": "", "py/app/main.py": "from shared import pick\n\n\ndef run():\n    pick.go()\n",
		"py/lib/pyproject.toml": "", "py/lib/shared/__init__.py": "", "py/lib/shared/pick.py": "def go():\n    pass\n",
		"py/alone/pyproject.toml": "", "py/alone/a.py": "import os\n",
	})
	t.Setenv(SCIPCacheEnv, t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "index.db")
	reg, runID, _ := indexTree(t, root, dbPath)
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(),
		Runner: &fakeIndexers{present: map[string]bool{"node": true, "scip-python": true}, pyIndex: true}}
	ran := func() string {
		t.Helper()
		out := RunCompilerIndexers(ctx, reg, runID, opts)
		if out.Err != nil {
			t.Fatal(out.Err)
		}
		var got []string
		for _, s := range out.Steps {
			if s.Ran {
				got = append(got, path.Base(s.Dir))
			} else if !s.Reused {
				t.Fatalf("%+v", s)
			}
		}
		slices.Sort(got)
		return strings.Join(got, " ")
	}
	for _, step := range []struct{ edit, want string }{
		{"", "alone app lib"}, {"", ""}, {"py/lib/shared/pick.py", "app lib"}, {"", ""},
	} {
		if step.edit != "" {
			if _, err := db.ExecContext(ctx, `UPDATE files SET content_hash = 'edited' WHERE path = ?`, step.edit); err != nil {
				t.Fatal(err)
			}
		}
		if got := ran(); got != step.want {
			t.Errorf("after editing %q: ran %q, want %q", step.edit, got, step.want)
		}
	}
}

// BenchmarkSiblingProjects is, on 100,000 files in 1,000 projects that each
// use two others, what a pass pays for all of its steps, by language.
func BenchmarkSiblingProjects(b *testing.B) {
	root := b.TempDir()
	files := map[indexer.Language][]model.File{}
	imports := map[string][]string{}
	for i := range 1000 {
		u, v := (i+1)/2, (i+2)/3
		for name, content := range map[string]string{
			"Cargo.toml": fmt.Sprintf("[package]\nname = \"p%d\"\n[dependencies]\np%d = { path = \"../p%d\" }\np%d = { path = \"../p%d\" }\n", i, u, u, v, v),
			"P.csproj":   fmt.Sprintf(`<ProjectReference Include="..\p%d\P.csproj" /><ProjectReference Include="..\p%d\P.csproj" />`, u, v),
		} {
			dir := filepath.Join(root, fmt.Sprintf("p%d", i))
			if err := os.MkdirAll(dir, 0o750); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				b.Fatal(err)
			}
		}
		files[indexer.LangRust] = append(files[indexer.LangRust], model.File{Path: fmt.Sprintf("p%d/Cargo.toml", i)})
		files[indexer.LangCSharp] = append(files[indexer.LangCSharp], model.File{Path: fmt.Sprintf("p%d/P.csproj", i)})
		files[indexer.LangPython] = append(files[indexer.LangPython], model.File{Path: fmt.Sprintf("p%d/pyproject.toml", i)})
		for j := range 99 {
			for l, ext := range map[indexer.Language]string{indexer.LangRust: "rust", indexer.LangCSharp: "csharp", indexer.LangPython: "python"} {
				files[l] = append(files[l], model.File{Path: fmt.Sprintf("p%d/src/m%d/deep/f%d.py", i, i, j), Language: ext, ContentHash: strings.Repeat("a", 64)})
			}
			imports[fmt.Sprintf("p%d/src/m%d/deep/f%d.py", i, i, j)] = []string{"os", fmt.Sprintf("m%d.deep.f1", u), fmt.Sprintf("m%d.deep.f2", v)}
		}
	}
	for _, l := range []indexer.Language{indexer.LangPython, indexer.LangRust, indexer.LangCSharp} {
		b.Run(string(l), func(b *testing.B) {
			for b.Loop() {
				s := &siblingSources{}
				if l == indexer.LangPython {
					s.py = pySiblingsOf(files[l], imports)
				} else {
					s.manifests = map[indexer.Language]*manifestSiblings{l: manifestSiblingsOf(root, l, files[l])}
				}
				for i := range 1000 {
					if i > 2 && len(s.lines(indexer.Project{Language: l, Dir: fmt.Sprintf("p%d", i)})) == 0 {
						b.Fatal("siblings missing")
					}
				}
			}
		})
	}
}

// TestAHostileBuildFileEnds: a build file is the repository's text. A path in
// it that is absolute, leaves the repository or holds a NUL names no sibling,
// and following it ends.
func TestAHostileBuildFileEnds(t *testing.T) {
	for _, ref := range []string{"\x00/etc/A.csproj", "\x00/", "/etc/A.csproj", "../../../etc/A.csproj", "\x00../../x/A.csproj", "a\x00/A.csproj"} {
		for _, tc := range []struct {
			lang       indexer.Language
			file, text string
		}{
			{indexer.LangCSharp, "Directory.Build.props", `<ProjectReference Include="` + ref + `" />`},
			{indexer.LangJava, "build.gradle", `includeBuild("` + ref + `"); implementation project(":` + ref + `")`},
		} {
			root := t.TempDir()
			writeSiblings(t, root, map[string]string{tc.file: tc.text})
			done := make(chan []string, 1)
			go func() {
				files := []model.File{{Path: tc.file}, {Path: "app/A.cs", Language: "csharp"}, {Path: "app/A.java", Language: "java"}}
				s := &siblingSources{manifests: map[indexer.Language]*manifestSiblings{tc.lang: manifestSiblingsOf(root, tc.lang, files)}}
				done <- s.lines(indexer.Project{Language: tc.lang, Dir: "app"})
			}()
			select {
			case lines := <-done:
				for _, l := range lines {
					if p := strings.TrimPrefix(l, "sibling:"); strings.HasPrefix(p, "/") || strings.HasPrefix(p, "..") || strings.HasPrefix(p, "\x00") {
						t.Errorf("%q in %s: %q", ref, tc.file, l)
					}
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("%q in %s: did not end", ref, tc.file)
			}
		}
	}
}
