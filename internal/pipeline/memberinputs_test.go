package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestAMembersBuildFileMakesTheIndexStale: what one member of a build declares
// decides what the code of the build, and of the members beside it, means. A
// build file elsewhere in the repository does not.
func TestAMembersBuildFileMakesTheIndexStale(t *testing.T) {
	t.Parallel()
	step := func(l indexer.Language, dir string) indexer.Step {
		return indexer.Step{Project: indexer.Project{Language: l, Dir: dir}}
	}
	const ws = `{"workspaces":["packages/*"]}`
	for _, tc := range []struct {
		name    string
		disk    map[string]string
		step    indexer.Step
		listed  []string // build files the index has, besides changed
		changed string
		stale   bool
	}{
		{"solution", nil, step(indexer.LangCSharp, "."), []string{"App.sln"}, "src/Core/Core.csproj", true},
		{"solution, shared properties", nil, step(indexer.LangCSharp, "."), []string{"App.sln"}, "src/Directory.Build.props", true},
		{"project beside another", nil, step(indexer.LangCSharp, "src/App"), []string{"App.sln", "src/App/App.csproj"}, "src/Core/Core.csproj", true},
		{"cargo workspace", nil, step(indexer.LangRust, "."), []string{"Cargo.toml"}, "crates/a/Cargo.toml", true},
		{"gradle subproject", nil, step(indexer.LangJava, "."), []string{"settings.gradle"}, "lib/build.gradle", true},
		{"gradle script applied", nil, step(indexer.LangJava, "."), []string{"build.gradle"}, "gradle/deps.gradle", true},
		{"bazel package", nil, step(indexer.LangJava, "."), []string{"MODULE.bazel"}, "lib/BUILD", true},
		{"maven module", nil, step(indexer.LangJava, "."), []string{"pom.xml"}, "core/pom.xml", true},
		{"maven module beside another", nil, step(indexer.LangJava, "web"), []string{"pom.xml", "web/pom.xml"}, "core/pom.xml", true},
		{"npm workspace, root", map[string]string{"package.json": ws}, step(indexer.LangTypeScript, "."), nil, "packages/lib/package.json", true},
		{"npm workspace, package beside another", map[string]string{"package.json": ws}, step(indexer.LangTypeScript, "packages/app"), nil, "packages/lib/package.json", true},
		{"npm workspace, tsconfig beside", map[string]string{"package.json": ws}, step(indexer.LangTypeScript, "packages/app"), nil, "packages/lib/tsconfig.build.json", true},
		{"pnpm workspace", map[string]string{"pnpm-workspace.yaml": "packages: ['packages/*']\n"}, step(indexer.LangTypeScript, "packages/app"), nil, "packages/lib/package.json", true},

		{"no workspace declared", map[string]string{"package.json": "{}"}, step(indexer.LangTypeScript, "web"), []string{"package.json"}, "docs/package.json", false},
		{"separate crates", nil, step(indexer.LangRust, "a"), []string{"a/Cargo.toml"}, "b/Cargo.toml", false},
		{"a name that starts alike", nil, step(indexer.LangRust, "a"), []string{"a/Cargo.toml"}, "ab/Cargo.toml", false},
		{"what a restore writes", nil, step(indexer.LangCSharp, "."), []string{"App.sln"}, "src/obj/App.csproj.nuget.g.props", false},
		{"another language's", nil, step(indexer.LangCSharp, "."), []string{"App.sln"}, "web/package.json", false},
	} {
		root := t.TempDir()
		for p, content := range tc.disk {
			if err := os.WriteFile(filepath.Join(root, p), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		files := func(hash string) []model.File {
			out := []model.File{{Path: tc.changed, ContentHash: hash}}
			for _, p := range tc.listed {
				out = append(out, model.File{Path: p, ContentHash: "same"})
			}
			return out
		}
		members := func(hash string) []string { return memberInputLines(root, tc.step.Project, memberFiles(files(hash))) }
		key := func(hash string) string { return cacheKey(root, tc.step, "1", "native", files(hash), members(hash)...) }
		if got := key("1") != key("2"); got != tc.stale {
			t.Errorf("%s: changing %s made the index stale: %v, want %v", tc.name, tc.changed, got, tc.stale)
		}
		dir := filepath.Join(root, filepath.FromSlash(tc.step.Project.Dir))
		digest := func(hash string) string { return buildInputsDigest(root, dir, members(hash)...) }
		if got := digest("1") != digest("2"); got != tc.stale {
			t.Errorf("%s: changing %s made an index pulled from CI stale: %v, want %v", tc.name, tc.changed, got, tc.stale)
		}
	}
}

// TestEveryMemberBuildFileIsInTheIndex: memberInputLines sees only what the
// index lists, so the files it looks for have to be there, with or without a
// grammar.
func TestEveryMemberBuildFileIsInTheIndex(t *testing.T) {
	names := []string{"pom.xml", "build.gradle", "build.gradle.kts", "gradle.properties", "BUILD", "BUILD.bazel", "defs.bzl",
		"App.sln", "App.slnx", "App.csproj", "Directory.Build.props", "Directory.Build.targets", "packages.lock.json",
		"Cargo.toml", "package.json", "tsconfig.json"}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "member"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(root, "member", n), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	files, err := reg.Files(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	files = memberFiles(files)
	have := map[string]bool{}
	for _, l := range []indexer.Language{indexer.LangJava, indexer.LangCSharp, indexer.LangRust, indexer.LangTypeScript} {
		for _, line := range memberInputLines(root, indexer.Project{Language: l, Dir: "."}, files) {
			p, hash, _ := strings.Cut(line, "\x00")
			have[p] = hash != ""
		}
	}
	for _, n := range names {
		if !have["member/"+n] {
			t.Errorf("member/%s is not in the index with a content hash", n)
		}
	}
}

// TestAWorkspaceMembersManifestRunsTheIndexerAgain is the reuse itself, on a
// workspace whose members the root run reads.
func TestAWorkspaceMembersManifestRunsTheIndexerAgain(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{
		"package.json": `{"workspaces":["packages/*"]}`, "a.ts": "function hello() {\n}\n",
	})
	if _, err := db.ExecContext(ctx, `INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, 'packages/lib/package.json', 'json', 'one')`, runID); err != nil {
		t.Fatal(err)
	}
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(),
		Runner: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}}
	run := func() CompilerIndexStep {
		t.Helper()
		out := RunCompilerIndexers(ctx, reg, runID, opts)
		if out.Err != nil || len(out.Steps) != 1 {
			t.Fatalf("%+v", out)
		}
		return out.Steps[0]
	}
	if s := run(); !s.Ran {
		t.Fatalf("first: %+v", s)
	}
	if s := run(); !s.Reused {
		t.Fatalf("nothing changed: %+v", s)
	}
	if _, err := db.ExecContext(ctx, `UPDATE files SET content_hash = 'two' WHERE path = 'packages/lib/package.json'`); err != nil {
		t.Fatal(err)
	}
	if s := run(); !s.Ran {
		t.Errorf("a member's package.json changed and the index was reused: %+v", s)
	}
}

// TestAGoWorkspaceMembersModuleFileChecksEveryGoFile: Go has no cached index
// to go stale. Its type check runs in the pass, and a go.mod changed anywhere,
// a member of a go.work included, takes away the limit to the files edited.
func TestAGoWorkspaceMembersModuleFileChecksEveryGoFile(t *testing.T) {
	for _, p := range []string{"go.work", "lib/go.mod"} {
		if got := scopedGoTypesFiles(context.Background(), nil, 0, t.TempDir(), "on", &reresolvePlan{},
			[]FileChange{{Path: p, Kind: ChangeModified}, {Path: "a.go", Kind: ChangeModified}}, nil, false); got != nil {
			t.Errorf("%s changed and the type check was limited to %v", p, got)
		}
	}
}

// BenchmarkMemberInputLines is, on a repository of 100,000 files with 1,000
// workspace packages, what a pass pays once (list) and what each of its steps
// pays (step).
func BenchmarkMemberInputLines(b *testing.B) {
	root := b.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"workspaces":["packages/*"]}`), 0o600); err != nil {
		b.Fatal(err)
	}
	var files []model.File
	hash := strings.Repeat("a", 64)
	for i := range 1000 {
		files = append(files, model.File{Path: fmt.Sprintf("packages/p%d/package.json", i), ContentHash: hash})
		for j := range 99 {
			files = append(files, model.File{Path: fmt.Sprintf("packages/p%d/src/deep/f%d.ts", i, j), ContentHash: hash})
		}
	}
	p := indexer.Project{Language: indexer.LangTypeScript, Dir: "packages/p7"}
	b.Run("list", func(b *testing.B) {
		for b.Loop() {
			memberFiles(files)
		}
	})
	manifests := memberFiles(files)
	b.Run("step", func(b *testing.B) {
		for b.Loop() {
			if len(memberInputLines(root, p, manifests)) != 1000 {
				b.Fatal("members missing")
			}
		}
	})
}
