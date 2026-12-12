package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
)

// The tests in this file pin what a new user sees on a first run. Each one is
// a defect that reached a person running `graphlume init --all`.

// TestProjectCommandsRefuseAHomeDirectory: run in ~, init walked every folder
// in the home directory (macOS asked for Music and Photos access), registered
// the home directory with every agent and wrote AGENTS.md into it.
func TestProjectCommandsRefuseAHomeDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, args := range [][]string{
		{"init", "--all", "--yes"}, {"init"}, {"setup", "--no-index"}, {"install", "--dry-run"},
		{"index"}, {"resolve"}, {"watch"},
	} {
		root := NewRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"--project", home, "--quiet"}, args...))
		err := root.ExecuteContext(context.Background())
		if err == nil || !strings.Contains(err.Error(), "your home directory, not a project") {
			t.Errorf("%v in the home directory: err = %v, want a refusal", args, err)
		}
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		t.Errorf("a refused command wrote %s into the home directory", e.Name())
	}
}

func TestRefuseBroadRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := filepath.Join(home, "work", "repo")
	if err := os.MkdirAll(project, 0o750); err != nil {
		t.Fatal(err)
	}
	fsRoot := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		fsRoot = filepath.VolumeName(home) + `\`
	}
	for _, tc := range []struct {
		root   string
		refuse bool
	}{
		{home, true},
		{filepath.Dir(home), true},
		{fsRoot, true},
		{project, false},
		{filepath.Join(home, "work"), false},
	} {
		err := refuseBroadRoot(tc.root)
		if (err != nil) != tc.refuse {
			t.Errorf("refuseBroadRoot(%s) = %v, refuse = %v", tc.root, err, tc.refuse)
		}
	}
	// Commands that only read an existing index, or clean up, are not refused.
	for _, name := range []string{"clean", "uninstall", "status", "ui", "serve", "doctor"} {
		if projectCommands["graphlume "+name] {
			t.Errorf("%s must keep working from a home directory", name)
		}
	}
}

func TestWatchAllAllowedFromHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	rootCmd := NewRoot()
	watchCmd, _, err := rootCmd.Find([]string{"watch"})
	if err != nil {
		t.Fatal(err)
	}
	if err := watchCmd.Flags().Set("all", "true"); err != nil {
		t.Fatal(err)
	}
	if shouldRefuseBroadRoot(watchCmd) {
		t.Error("graphlume watch --all should be allowed from $HOME")
	}
}

func TestHooksInstallNotCaughtByBroadRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	rootCmd := NewRoot()
	for _, path := range [][]string{{"hooks", "install"}, {"indexers", "install"}} {
		sub, _, err := rootCmd.Find(path)
		if err != nil {
			t.Fatalf("Find(%v): %v", path, err)
		}
		if shouldRefuseBroadRoot(sub) {
			t.Errorf("%q should not be caught by broad-root check", sub.CommandPath())
		}
	}
	installCmd, _, err := rootCmd.Find([]string{"install"})
	if err != nil {
		t.Fatal(err)
	}
	if !shouldRefuseBroadRoot(installCmd) {
		t.Error("graphlume install should still be caught by broad-root check")
	}
}

type scriptedRunner struct {
	calls []string
	fail  map[string]bool
}

func (r *scriptedRunner) LookPath(name string) (string, error) { return name, nil }

func (r *scriptedRunner) Run(_ context.Context, dir string, argv []string, out io.Writer) error {
	r.calls = append(r.calls, filepath.Base(dir))
	if r.fail[filepath.Base(dir)] {
		_, _ = io.WriteString(out, "go: downloading something\ngo: go.mod requires go >= 9.9\n")
		return errors.New("exit status 1")
	}
	return nil
}

// TestSetupInManyDirectoriesPrintsOneProgressLineEach: preparing 1,213 Go
// modules printed "$ go mod download" 1,213 times, never saying which module,
// and the first module that failed stopped all the others.
func TestSetupInManyDirectoriesPrintsOneProgressLineEach(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	var dirs []string
	for _, d := range []string{"a", "b", "c"} {
		dirs = append(dirs, filepath.Join(root, d))
	}
	run := &scriptedRunner{fail: map[string]bool{"b": true}}
	var out bytes.Buffer
	g := &Global{}
	g.cfg.RepoRoot = root
	s := &guidedSetup{ctx: context.Background(), g: g, cfg: g.cfg, out: &out, run: run}
	if err := s.runEach(dirs, [][]string{{"go", "mod", "download"}}); err != nil {
		t.Fatalf("one failing directory of three must not fail the step: %v", err)
	}
	text := out.String()
	if n := strings.Count(text, "$ go mod download"); n != 1 {
		t.Errorf("the command is printed %d times, want once:\n%s", n, text)
	}
	for _, want := range []string{"(in each of 3 directories)", "[1/3] a", "[2/3] b", "[3/3] c",
		"1 of 3 directories could not be prepared", "go.mod requires go >= 9.9"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	if strings.Join(run.calls, ",") != "a,b,c" {
		t.Errorf("ran in %v, want every directory despite the failure in b", run.calls)
	}
}

// TestGoRunsWithoutDownloadingAToolchain: a go.mod asking for a newer Go made
// `go mod download` fetch a whole toolchain that the offer never mentioned.
func TestGoRunsWithoutDownloadingAToolchain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in go is a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"GOTOOLCHAIN=$GOTOOLCHAIN\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o700); err != nil { //nolint:gosec // a test stand-in
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GOTOOLCHAIN", "")
	var out bytes.Buffer
	if err := (execSetupRunner{}).Run(context.Background(), t.TempDir(), []string{"go", "mod", "download"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "GOTOOLCHAIN=local" {
		t.Errorf("go ran with %q, want GOTOOLCHAIN=local", got)
	}
	t.Setenv("GOTOOLCHAIN", "go1.99.0")
	out.Reset()
	if err := (execSetupRunner{}).Run(context.Background(), t.TempDir(), []string{"go", "version"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "GOTOOLCHAIN=go1.99.0" {
		t.Errorf("a GOTOOLCHAIN the user set was replaced: %q", got)
	}
}

// TestUserLevelRegistrationNamesNoProject: after `init --all` in six projects,
// ~/.claude.json pointed at the sixth, so an agent in any of the other five
// read the wrong index. Project files keep their project; shared files name none.
func TestUserLevelRegistrationNamesNoProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var roots []string
	for i := 0; i < 3; i++ {
		root := filepath.Join(t.TempDir(), "project")
		if err := os.MkdirAll(root, 0o750); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, root)
		spec := agentServerSpec{Name: agentMCPName, Command: "graphlume",
			Args: []string{"--project", root, "serve", "--profile", "compact", "--audit-log", filepath.Join(root, IndexDir, "audit.jsonl")}}
		// createAll: write the configs whether or not Claude Code is
		// installed, so the test does not depend on this machine's PATH.
		if _, err := installClients(home, root, spec, true, false, false, []string{"claude-code"}); err != nil {
			t.Fatal(err)
		}
	}
	user, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		if strings.Contains(string(user), root) {
			t.Errorf("~/.claude.json names project %s:\n%s", root, user)
		}
	}
	if !strings.Contains(string(user), `"other"`) || !strings.Contains(string(user), `"serve"`) {
		t.Errorf("~/.claude.json lost a server or the GraphLume entry:\n%s", user)
	}
	for _, root := range roots {
		proj, err := os.ReadFile(filepath.Join(root, ".mcp.json"))
		if err != nil {
			t.Fatalf("no project registration for %s: %v", root, err)
		}
		// The project file is committed and shared, so it carries no local
		// path: the server finds the project from where it is started.
		if strings.Contains(string(proj), root) {
			t.Errorf("%s/.mcp.json names a local path:\n%s", root, proj)
		}
		if !strings.Contains(string(proj), `"serve"`) || !strings.Contains(string(proj), `"graphlume"`) {
			t.Errorf("%s/.mcp.json lost the GraphLume entry:\n%s", root, proj)
		}
	}
}

func TestServeFindsTheIndexAboveItsWorkingFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "code", "app")
	deep := filepath.Join(root, "services", "api")
	if err := os.MkdirAll(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deep, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectIndexPath(root), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := nearestIndexedRoot(deep); got != root {
		t.Errorf("nearestIndexedRoot(%s) = %q, want %q", deep, got, root)
	}
	if got := nearestIndexedRoot(filepath.Join(home, "elsewhere")); got != "" {
		t.Errorf("a folder outside any project found %q", got)
	}
}

// TestCompilerSummaryIsOneBlockPerIndexer: a monorepo of six TypeScript apps
// printed "1 files covered, 0 calls proven, ..." six times.
func TestCompilerSummaryIsOneBlockPerIndexer(t *testing.T) {
	parallelTest(t)
	var o pipeline.CompilerIndexOutcome
	for _, d := range []string{"web0", "web1", "web2"} {
		s := pipeline.CompilerIndexStep{Indexer: "scip-typescript", Version: "0.3.14", Language: "typescript", Dir: d}
		s.Import.Ingest.DocumentsMatched = 2
		s.Import.Promote.Promoted = 1
		o.Steps = append(o.Steps, s)
	}
	var out bytes.Buffer
	renderCompilerIndexers(&out, config.AccuracyAuto, o)
	text := out.String()
	if n := strings.Count(text, "files covered"); n != 1 {
		t.Errorf("the totals line is printed %d times, want once:\n%s", n, text)
	}
	for _, want := range []string{"read 3 projects (web0, web1, web2)", "6 files covered, 3 calls proven"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary lacks %q:\n%s", want, text)
		}
	}
}

// TestInitAllRepairsADamagedIndex: a damaged index had no repair path short of
// deleting it by hand. init --all moves it aside, keeps it, and rebuilds.
func TestInitAllRepairsADamagedIndex(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if _, err := run(t, root, "init"); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(root, IndexDir, IndexFile)
	if err := os.WriteFile(db, []byte("not a database at all, just bytes on disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "init")
	if err != nil {
		t.Fatalf("init on a damaged index: %v\n%s", err, out)
	}
	if !strings.Contains(out, "was damaged") {
		t.Errorf("init did not say the index was damaged:\n%s", out)
	}
	backups, _ := filepath.Glob(db + ".damaged-*")
	if len(backups) != 1 {
		t.Fatalf("want one backup of the damaged file, found %v", backups)
	}
	if _, err := run(t, root, "status"); err != nil {
		t.Errorf("status after the repair: %v", err)
	}
}

// TestSetupFailureInEveryDirectoryIsReportedOnce: when every directory failed,
// "2 of 2 directories could not be prepared" was printed and then the caller's
// "Failed: ..." said the same thing again.
func TestSetupFailureInEveryDirectoryIsReportedOnce(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	dirs := []string{filepath.Join(root, "a"), filepath.Join(root, "b")}
	run := &scriptedRunner{fail: map[string]bool{"a": true, "b": true}}
	var out bytes.Buffer
	g := &Global{}
	g.cfg.RepoRoot = root
	s := &guidedSetup{ctx: context.Background(), g: g, cfg: g.cfg, out: &out, run: run}
	if err := s.runEach(dirs, [][]string{{"go", "mod", "download"}}); err == nil {
		t.Fatal("every directory failed, yet the step reported success")
	}
	if strings.Contains(out.String(), "could not be prepared") {
		t.Errorf("the failure is summarised here and again by the caller:\n%s", out.String())
	}
}

// TestALongStepKeepsSayingItIsRunning: installing scip-python printed nothing
// for 58 seconds, which a person reads as a hang. The ticks are driven by the
// test, so the result does not depend on how busy the machine is.
func TestALongStepKeepsSayingItIsRunning(t *testing.T) {
	ticks := make(chan time.Time)
	prev := heartbeatTicker
	heartbeatTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	t.Cleanup(func() { heartbeatTicker = prev })
	var out lockedBuffer
	s := &guidedSetup{ctx: context.Background(), out: &out}
	stop := s.heartbeat("still installing scip-python")
	ticks <- time.Now() // each send returns once the heartbeat has taken it
	ticks <- time.Now()
	stop()
	if n := strings.Count(out.String(), "still installing scip-python"); n != 2 {
		t.Errorf("two ticks printed %d line(s):\n%s", n, out.String())
	}
	select {
	case ticks <- time.Now():
		t.Error("the heartbeat still takes ticks after the step finished")
	case <-time.After(50 * time.Millisecond):
	}
}

// TestAnOfferThatNamedAGoDownloadMakesIt: the offer for modules that need a
// newer Go names that Go and is accepted; the go command then runs with it,
// instead of the GOTOOLCHAIN=local that made all six modules fail.
func TestAnOfferThatNamedAGoDownloadMakesIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in go is a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"GOTOOLCHAIN=$GOTOOLCHAIN\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o700); err != nil { //nolint:gosec // a test stand-in
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GOTOOLCHAIN", "")
	var out bytes.Buffer
	ctx := withSetupEnv(context.Background(), []string{"GOTOOLCHAIN=go1.26.5"})
	if err := (execSetupRunner{}).Run(ctx, t.TempDir(), []string{"go", "mod", "download"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "GOTOOLCHAIN=go1.26.5" {
		t.Errorf("go ran with %q, want the Go the offer named", got)
	}
}

// TestGuidanceIsReportedOnce: init printed each file it changed and then the
// same thing again as a summary; a fifth `init --all` said it a fifth time.
func TestGuidanceIsReportedOnce(t *testing.T) {
	parallelTest(t)
	for lines, want := range map[string]string{
		"created AGENTS.md with guidance\nappended guidance to CLAUDE.md\n":              "Agent guidance: created AGENTS.md; added to CLAUDE.md",
		"guidance already present in AGENTS.md\nguidance already present in CLAUDE.md\n": "Agent guidance already in AGENTS.md, CLAUDE.md",
		"guidance already present in AGENTS.md\nupdated guidance in CLAUDE.md\n":         "Agent guidance: updated in CLAUDE.md",
		"": "",
	} {
		if got := guidanceSummary(lines); got != want {
			t.Errorf("guidanceSummary(%q) = %q, want %q", lines, got, want)
		}
	}
}

// TestAndroidJavaIsNotSuggestedAnInstall: the closing "Suggested" line told a
// repository whose Java is all Android to switch runners, which cannot help.
func TestAndroidJavaIsNotSuggestedAnInstall(t *testing.T) {
	parallelTest(t)
	sugg := []indexer.Suggestion{{Language: "java"}, {Language: "csharp"}}
	android := "Android Gradle project detected; scip-java does not index Android builds"
	got := withoutUnindexable(append([]indexer.Suggestion(nil), sugg...), []pipeline.CompilerIndexStep{
		{Language: "java", Skipped: android}, {Language: "java", Skipped: android},
	})
	if len(got) != 1 || got[0].Language != "csharp" {
		t.Errorf("got %+v, want only csharp", got)
	}
	// One Java project that is not Android keeps the suggestion.
	got = withoutUnindexable(append([]indexer.Suggestion(nil), sugg...), []pipeline.CompilerIndexStep{
		{Language: "java", Skipped: android}, {Language: "java", Skipped: "scip-java is not installed"},
	})
	if len(got) != 2 {
		t.Errorf("got %+v, want both suggestions", got)
	}
}

// TestAYesToAJavaBuildIsRememberedAndInstalls: the yes is recorded for this
// repository in the user config, this run's resolve sees it, and scip-java
// is installed.
func TestAYesToAJavaBuildIsRememberedAndInstalls(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.yml")
	var installed []indexer.Install
	prev := setupProvision
	setupProvision = func(_ context.Context, _ indexer.Plan, ins []indexer.Install, _ indexer.Options) ([]indexer.Installed, []indexer.ProvisionFailure) {
		installed = append(installed, ins...)
		return []indexer.Installed{{Indexer: ins[0].Indexer, Version: "0.14.1"}}, nil
	}
	t.Cleanup(func() { setupProvision = prev })

	pin, _ := indexer.PinFor(indexer.LangJava)
	it := indexer.SetupItem{
		Key: "build:java:.", Kind: indexer.SetupBuildConsent, Language: "Java", Question: "Index Java?",
		Install: &indexer.Install{Indexer: pin.Indexer, Language: indexer.LangJava, Pin: pin},
	}
	var out lockedBuffer
	g := &Global{cfg: config.Config{RepoRoot: root}}
	s := &guidedSetup{ctx: context.Background(), g: g, cfg: g.cfg, out: &out, configPath: cfgPath,
		allowBuild: true, declined: map[string]bool{}, present: map[string]bool{}}
	s.offer(it)

	if len(installed) != 1 || installed[0].Indexer != indexer.SCIPJava {
		t.Fatalf("installed %+v, want scip-java\n%s", installed, out.String())
	}
	if !g.cfg.RepoBuildAllowed("java") {
		t.Error("this run's configuration does not carry the yes, so resolve would ask again")
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(b), root) {
		t.Errorf("the yes is not in the user config (%v):\n%s", err, b)
	}

	// Without --allow-repo-build and without a terminal, nothing runs.
	installed = nil
	s2 := &guidedSetup{ctx: context.Background(), g: &Global{cfg: config.Config{RepoRoot: t.TempDir()}}, out: &out,
		configPath: cfgPath, declined: map[string]bool{}, present: map[string]bool{}}
	s2.cfg = s2.g.cfg
	s2.offer(it)
	if len(installed) != 0 {
		t.Error("a repository build was agreed to without a yes")
	}
}

// TestOldGuidanceBlockIsReplaced: a project set up by an older version keeps
// the guidance it was given unless the block is replaced; v1.0.0's told agents
// to rebuild an index whenever a server started outside the project said
// there was none.
func TestOldGuidanceBlockIsReplaced(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	old := agentGuidanceOpen + "\n## GraphLume\n- \"No index has been built\" ... Run `graphlume index`.\n" + agentGuidanceClose + "\n"
	user := "# Team notes\n\nKeep this line.\n\n"
	after := "\n## After\nAnd this one.\n"
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte(user+old+after), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ensureBlock(&out, root, "CLAUDE.md", agentGuidance, agentGuidanceOpen, agentGuidanceClose, false, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	got := string(b)
	if !strings.HasPrefix(got, user) || !strings.HasSuffix(got, after) {
		t.Errorf("text around the block changed:\n%s", got)
	}
	if strings.Contains(got, "Run `graphlume index`.") || !strings.Contains(got, "graphlume status") {
		t.Errorf("the old block was not replaced:\n%s", got)
	}
	if strings.Count(got, agentGuidanceOpen) != 1 {
		t.Errorf("%d guidance blocks, want 1", strings.Count(got, agentGuidanceOpen))
	}
	if !strings.Contains(out.String(), "updated guidance in CLAUDE.md") {
		t.Errorf("output: %q", out.String())
	}
	// A second run changes nothing.
	out.Reset()
	if err := ensureBlock(&out, root, "CLAUDE.md", agentGuidance, agentGuidanceOpen, agentGuidanceClose, false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "already present") {
		t.Errorf("second run: %q", out.String())
	}
}

// TestABlockWithNoEndMarkerIsLeftAlone: a hand-edited block that lost its end
// marker is not guessed at.
func TestABlockWithNoEndMarkerIsLeftAlone(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	body := "notes\n" + agentGuidanceOpen + "\nedited by hand, end marker deleted\n"
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ensureBlock(&out, root, "AGENTS.md", agentGuidance, agentGuidanceOpen, agentGuidanceClose, true, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "AGENTS.md")); string(b) != body {
		t.Errorf("the file changed:\n%s", b)
	}
	if !strings.Contains(out.String(), "no end marker") {
		t.Errorf("output: %q", out.String())
	}
}

// TestTheLockHolderIsNamedWithItsCommandAndAge: "another index is running
// (pid 4242)" did not say whether it was a twenty-minute rebuild or a stray
// hook, so people and agents started a second one.
func TestTheLockHolderIsNamedWithItsCommandAndAge(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	lock := filepath.Join(dir, "reindex.lock")
	started := time.Now().Add(-90 * time.Second).Unix()
	if err := os.WriteFile(lock+".pid", []byte(fmt.Sprintf("4242\ngraphlume resolve\n%d\n", started)), 0o600); err != nil {
		t.Fatal(err)
	}
	got := lockHolder(lock)
	for _, want := range []string{"pid 4242", "graphlume resolve", "running for 1m3"} {
		if !strings.Contains(got, want) {
			t.Errorf("holder %q lacks %q", got, want)
		}
	}
	// A sidecar from an older version holds only the pid.
	if err := os.WriteFile(lock+".pid", []byte("77\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := lockHolder(lock); got != "pid 77" {
		t.Errorf("old sidecar: %q", got)
	}
}
