package indexer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestAnEarlierIndexOutlivesARunThatFails: the index a run replaces is
// replaced by a complete new one or not at all.
func TestAnEarlierIndexOutlivesARunThatFails(t *testing.T) {
	t.Parallel()
	root := writeRepo(t, map[string]string{"Gemfile": "", "app.rb": "def hello; end\n"})
	outDir := t.TempDir()
	kept := filepath.Join(outDir, "ruby.scip")
	if err := os.WriteFile(kept, []byte("earlier"), 0o600); err != nil {
		t.Fatal(err)
	}
	half := func(code int, content string) func(Command) (Result, error) {
		return func(c Command) (Result, error) {
			return Result{ExitCode: code}, os.WriteFile(rubyArg(c, "--index-file"), []byte(content), 0o600)
		}
	}
	for _, tc := range []struct {
		name string
		tool func(Command) (Result, error)
		want string
	}{
		{"exits 1 half way", half(1, "half"), "earlier"},
		{"writes nothing", func(Command) (Result, error) { return Result{}, nil }, "earlier"},
		{"writes an empty file", half(0, ""), "earlier"},
		{"succeeds", scipRubyStandIn, string(minimalSCIPIndex)},
	} {
		r := newFakeRunner("scip-ruby")
		r.handle("scip-ruby", tc.tool)
		res, err := (&Executor{Runner: r, RunnerKind: RunnerNative}).Run(context.Background(),
			Installed{Indexer: SCIPRuby, Path: fakeBin("scip-ruby")}, Project{Language: LangRuby, Dir: "."}, root, outDir)
		if (err == nil) != (tc.name == "succeeds") {
			t.Errorf("%s: err = %v", tc.name, err)
		}
		if err == nil && res.IndexPath != kept {
			t.Errorf("%s: index at %s, want %s", tc.name, res.IndexPath, kept)
		}
		if b, _ := os.ReadFile(kept); string(b) != tc.want {
			t.Errorf("%s: the index holds %q, want %q", tc.name, b, tc.want)
		}
		if left, _ := os.ReadDir(outDir); len(left) != 1 {
			t.Errorf("%s: left %v beside the index", tc.name, left)
		}
	}
}

// TestAKilledIndexerIsReportedByItsSignal: a process ended by a signal has no
// exit code, and was reported as "exited -1".
func TestAKilledIndexerIsReportedByItsSignal(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no signals")
	}
	res, err := ExecRunner{}.Run(context.Background(), helperCommand(t, "killed"))
	if err != nil {
		t.Fatal(err)
	}
	root := writeRepo(t, map[string]string{"Gemfile": "", "app.rb": "def hello; end\n"})
	ex, _, err := runRuby(t, root, func(Command) (Result, error) { return res, nil })
	if err == nil {
		t.Fatal("a killed indexer was reported as a success")
	}
	if msg := err.Error(); !strings.Contains(msg, "signal: killed") || strings.Contains(msg, "-1") {
		t.Errorf("error = %q, want it to name the signal", msg)
	}
	if !strings.Contains(ex.Diagnostic, "memory") {
		t.Errorf("diagnostic = %q, want the usual cause", ex.Diagnostic)
	}
}

// TestBuildsAreOfflineWhenDownloadsAreForbidden: scip-dotnet restores packages
// and a Maven or Gradle build fetches them, unless each is told not to.
func TestBuildsAreOfflineWhenDownloadsAreForbidden(t *testing.T) {
	t.Parallel()
	const mavenConfig = ".mvn/maven.config"
	for _, off := range []bool{true, false} {
		build := func(ix Indexer, p Project, files map[string]string) (Command, string) {
			t.Helper()
			repo := writeRepo(t, files)
			e := &Executor{Runner: newFakeRunner("java", "mvn", "gradle", "dotnet"), RunnerKind: RunnerNative, NoDownloads: off, AllowRepoBuild: true}
			out := t.TempDir()
			cmd, err := e.command(Installed{Indexer: ix, Path: fakeBin(string(ix))}, p, "", repo, repo, out, filepath.Join(out, "x.scip"))
			if err != nil {
				t.Fatal(err)
			}
			return cmd, repo
		}
		cmd, _ := build(SCIPDotnet, Project{Language: LangCSharp, Dir: "."}, map[string]string{"a.csproj": "<Project/>"})
		if got := slices.Contains(cmd.Args, "--skip-dotnet-restore"); got != off {
			t.Errorf("downloads forbidden %v: scip-dotnet args %v", off, cmd.Args)
		}
		cmd, _ = build(SCIPJava, Project{Language: LangJava, Dir: ".", Markers: []string{"build.gradle"}}, map[string]string{"build.gradle": ""})
		if got := slices.Contains(cmd.Args, "--offline"); got != off {
			t.Errorf("downloads forbidden %v: Gradle args %v", off, cmd.Args)
		}
		cmd, repo := build(SCIPJava, Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}},
			map[string]string{"pom.xml": "<project/>", mavenConfig: "-T4"})
		if got := envValue(cmd.Env, "MAVEN_ARGS") == "-o"; got != off {
			t.Errorf("downloads forbidden %v: MAVEN_ARGS=%q", off, envValue(cmd.Env, "MAVEN_ARGS"))
		}
		want := "-T4"
		if off {
			want = "-T4\n-o\n"
		}
		if b, _ := os.ReadFile(filepath.Join(repo, mavenConfig)); string(b) != want {
			t.Errorf("downloads forbidden %v: maven.config = %q, want %q", off, b, want)
		}
	}
}

// TestMavenOfflineWritesWhereMavenReads: the nearest .mvn at or above the
// project, inside the tree, and one in the project when there is none.
func TestMavenOfflineWritesWhereMavenReads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ have, rel, want string }{
		{"", "", ".mvn/maven.config"},
		{"", "svc/a", "svc/a/.mvn/maven.config"},
		{".mvn/jvm.config", "svc/a", ".mvn/maven.config"},
		{"svc/.mvn/jvm.config", "svc/a", "svc/.mvn/maven.config"},
	} {
		files := map[string]string{"svc/a/pom.xml": "<project/>"}
		if tc.have != "" {
			files[tc.have] = ""
		}
		root := writeRepo(t, files)
		if err := mavenOffline(root, tc.rel); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(tc.want))); err != nil || string(b) != "-o\n" {
			t.Errorf("%+v: %q, %v", tc, b, err)
		}
	}
	root, outside := writeRepo(t, map[string]string{"pom.xml": ""}), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".mvn")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := mavenOffline(root, ""); err == nil {
		t.Error("a .mvn that leads out of the tree was accepted")
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("written outside the tree: %v", left)
	}
}
