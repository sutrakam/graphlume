package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// cleanLab is a home with three projects set up as `init --claude` leaves
// them: an index, the Claude hook, the ignore lines, git hooks and a registry
// entry; a user hook and a user ignore line sit beside GraphLume's.
type cleanLab struct {
	home  string
	roots map[string]string // name -> directory
}

func newCleanLab(t *testing.T) *cleanLab {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("GRAPHLUME_SCIP_CACHE_DIR", "")
	lab := &cleanLab{home: home, roots: map[string]string{}}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		root := filepath.Join(t.TempDir(), name)
		idx := filepath.Join(root, IndexDir)
		if err := os.MkdirAll(filepath.Join(root, ".git", "hooks"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(idx, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(idx, IndexFile), []byte("index of "+name), 0o600); err != nil {
			t.Fatal(err)
		}
		// A user's own ignore line and hook, which cleaning must leave.
		if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("node_modules/\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o750); err != nil {
			t.Fatal(err)
		}
		user := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"my-own-hook"}]}]}}`
		if err := os.WriteFile(filepath.Join(root, ".claude", "settings.json"), []byte(user), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := setupClaudeHook(root); err != nil {
			t.Fatal(err)
		}
		if _, err := InstallCommitHook(root, "graphlume"); err != nil {
			t.Fatal(err)
		}
		if err := multirepo.RegisterProject(context.Background(), home, multirepo.ProjectEntry{
			Name: name, RootPath: root, DBPath: filepath.Join(idx, IndexFile),
		}); err != nil {
			t.Fatal(err)
		}
		lab.roots[name] = root
	}
	return lab
}

func (l *cleanLab) read(t *testing.T, name, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(l.roots[name], rel))
	if err != nil {
		return ""
	}
	return string(b)
}

func (l *cleanLab) exists(name, rel string) bool {
	_, err := os.Stat(filepath.Join(l.roots[name], rel))
	return err == nil
}

func (l *cleanLab) registered(t *testing.T, name string) bool {
	t.Helper()
	reg, err := multirepo.LoadGlobalRegistry(l.home)
	if err != nil {
		t.Fatal(err)
	}
	return projectRegistered(reg, l.roots[name])
}

// untouched asserts that a project still has everything init gave it.
func (l *cleanLab) untouched(t *testing.T, name string) {
	t.Helper()
	if !l.exists(name, filepath.Join(IndexDir, IndexFile)) {
		t.Errorf("%s lost its index", name)
	}
	if !strings.Contains(l.read(t, name, ".claude/settings.json"), "graphlume hook") {
		t.Errorf("%s lost the Claude hook", name)
	}
	if !strings.Contains(l.read(t, name, ".gitignore"), teeIgnore) || !strings.Contains(l.read(t, name, ".claudeignore"), teeIgnore) {
		t.Errorf("%s lost an ignore line", name)
	}
	if !hasManagedHooks(l.roots[name]) {
		t.Errorf("%s lost its git hooks", name)
	}
	if !l.registered(t, name) {
		t.Errorf("%s lost its registry entry", name)
	}
}

// clean runs the clean command from root with the arguments.
func (l *cleanLab) clean(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	cmd := newCleanCmd(&Global{cfg: config.Config{RepoRoot: root}})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append(args, "--yes"))
	err := cmd.Execute()
	return out.String(), err
}

func TestCleanOneProjectTakesEverythingItOwnsAndNothingElse(t *testing.T) {
	lab := newCleanLab(t)
	out, err := lab.clean(t, lab.roots["alpha"])
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if lab.exists("alpha", IndexDir) || lab.registered(t, "alpha") || hasManagedHooks(lab.roots["alpha"]) {
		t.Errorf("alpha was not cleaned completely:\n%s", out)
	}
	settings := lab.read(t, "alpha", ".claude/settings.json")
	if strings.Contains(settings, "graphlume hook") {
		t.Errorf("the Claude hook is still in alpha's settings:\n%s", settings)
	}
	if !strings.Contains(settings, "my-own-hook") {
		t.Errorf("the user's own hook was removed:\n%s", settings)
	}
	if got := lab.read(t, "alpha", ".gitignore"); strings.Contains(got, teeIgnore) || !strings.Contains(got, "node_modules/") {
		t.Errorf(".gitignore is %q: want the tee line gone and node_modules/ kept", got)
	}
	if strings.Contains(lab.read(t, "alpha", ".claudeignore"), teeIgnore) {
		t.Error(".claudeignore still lists the tee directory")
	}
	lab.untouched(t, "beta")
	lab.untouched(t, "gamma")
}

func TestCleanOnlyAndKeepChooseTheParts(t *testing.T) {
	lab := newCleanLab(t)
	if out, err := lab.clean(t, lab.roots["alpha"], "--only", "claude,hooks"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !lab.exists("alpha", filepath.Join(IndexDir, IndexFile)) || !lab.registered(t, "alpha") {
		t.Error("--only claude,hooks removed the index or the registry entry")
	}
	if strings.Contains(lab.read(t, "alpha", ".claude/settings.json"), "graphlume hook") || hasManagedHooks(lab.roots["alpha"]) {
		t.Error("--only claude,hooks left the Claude hook or the git hooks")
	}
	if !strings.Contains(lab.read(t, "alpha", ".gitignore"), teeIgnore) {
		t.Error("--only claude,hooks touched the ignore files")
	}

	if out, err := lab.clean(t, lab.roots["beta"], "--keep", "index,registry,cache"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !lab.exists("beta", filepath.Join(IndexDir, IndexFile)) || !lab.registered(t, "beta") {
		t.Error("--keep index,registry removed what it was told to keep")
	}
	if strings.Contains(lab.read(t, "beta", ".claude/settings.json"), "graphlume hook") {
		t.Error("--keep index,registry left the Claude hook")
	}

	if _, err := lab.clean(t, lab.roots["gamma"], "--only", "claude", "--keep", "index"); err == nil {
		t.Error("--only with --keep was accepted")
	}
	if _, err := lab.clean(t, lab.roots["gamma"], "--only", "bogus"); err == nil || !strings.Contains(err.Error(), "unknown part") {
		t.Errorf("an unknown part gave %v", err)
	}
}

func TestCleanNamedProjectsFromAnywhere(t *testing.T) {
	lab := newCleanLab(t)
	elsewhere := t.TempDir() // not a project: --project must not need to be run inside one
	out, err := lab.clean(t, elsewhere, "--target", "alpha", "--target", lab.roots["beta"])
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"alpha", "beta"} {
		if lab.exists(name, IndexDir) || lab.registered(t, name) {
			t.Errorf("%s was not cleaned:\n%s", name, out)
		}
	}
	lab.untouched(t, "gamma")

	if _, err := lab.clean(t, elsewhere, "--target", "nobody"); err == nil || !strings.Contains(err.Error(), "nobody") {
		t.Errorf("a name that is no project gave %v", err)
	}
	lab.untouched(t, "gamma")
}

func TestCleanAllProjectsLeavesTheMachineAlone(t *testing.T) {
	lab := newCleanLab(t)
	// The user's machine-wide Claude registration, which a project cleanup
	// must never touch.
	claudeJSON := filepath.Join(lab.home, ".claude.json")
	global := `{"mcpServers":{"graphlume":{"command":"graphlume","args":["serve"]}}}`
	if err := os.WriteFile(claudeJSON, []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := lab.clean(t, t.TempDir(), "--all-projects")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if lab.exists(name, IndexDir) || lab.registered(t, name) || strings.Contains(lab.read(t, name, ".claude/settings.json"), "graphlume hook") {
			t.Errorf("%s was not cleaned:\n%s", name, out)
		}
	}
	if b, _ := os.ReadFile(claudeJSON); string(b) != global {
		t.Errorf("--all-projects changed the machine-wide Claude registration: %s", b)
	}
	if _, err := os.Stat(filepath.Join(lab.home, ".graphlume")); err != nil {
		t.Errorf("--all-projects removed ~/.graphlume: %v", err)
	}
}

func TestCleanEverythingCleansEveryProjectTheSameWay(t *testing.T) {
	lab := newCleanLab(t)
	out, err := lab.clean(t, lab.roots["alpha"], "--everything")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"alpha", "beta", "gamma"} {
		// The other projects used to keep their Claude hook and ignore lines.
		if lab.exists(name, IndexDir) || strings.Contains(lab.read(t, name, ".claude/settings.json"), "graphlume hook") ||
			strings.Contains(lab.read(t, name, ".gitignore"), teeIgnore) || hasManagedHooks(lab.roots[name]) {
			t.Errorf("%s was not cleaned like the others:\n%s", name, out)
		}
		if !strings.Contains(lab.read(t, name, ".claude/settings.json"), "my-own-hook") {
			t.Errorf("%s lost the user's own hook", name)
		}
	}
	if _, err := os.Stat(filepath.Join(lab.home, ".graphlume")); !os.IsNotExist(err) {
		t.Errorf("--everything left ~/.graphlume (%v)", err)
	}
}

func TestCleanDryRunWritesNothing(t *testing.T) {
	lab := newCleanLab(t)
	for _, args := range [][]string{{"--dry-run"}, {"--all-projects", "--dry-run"}, {"--everything", "--dry-run"}} {
		out, err := lab.clean(t, lab.roots["alpha"], args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		for _, name := range []string{"alpha", "beta", "gamma"} {
			lab.untouched(t, name)
		}
		if !strings.Contains(out, "Would") {
			t.Errorf("%v: a preview should say what it would do:\n%s", args, out)
		}
	}
}

func TestCleanIsIdempotent(t *testing.T) {
	lab := newCleanLab(t)
	if out, err := lab.clean(t, lab.roots["alpha"]); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err := lab.clean(t, lab.roots["alpha"])
	if err != nil {
		t.Fatalf("a second clean failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "already clean") {
		t.Errorf("a second clean should say there was nothing to do:\n%s", out)
	}
}

func TestCleanAProjectWhoseDirectoryIsGone(t *testing.T) {
	lab := newCleanLab(t)
	if err := os.RemoveAll(lab.roots["beta"]); err != nil {
		t.Fatal(err)
	}
	out, err := lab.clean(t, t.TempDir(), "--target", "beta")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if lab.registered(t, "beta") {
		t.Errorf("the missing project is still registered:\n%s", out)
	}
	lab.untouched(t, "alpha")
}

func TestCleanListSaysWhatEachProjectHolds(t *testing.T) {
	lab := newCleanLab(t)
	if err := os.RemoveAll(lab.roots["gamma"]); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printCleanList(&out, lab.home); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"alpha", "beta", "gamma", "index", "claude", "hooks", "ignore", "registry", "directory is gone"} {
		if !strings.Contains(got, want) {
			t.Errorf("the list lacks %q:\n%s", want, got)
		}
	}
}

func TestCleanRefusesHomeAndSharedNames(t *testing.T) {
	lab := newCleanLab(t)
	if _, err := lab.clean(t, lab.home); err == nil {
		t.Error("cleaning the home directory was accepted")
	}
	// Two projects that share a configured name: the name alone must not pick
	// one. (Ids come from the directory and are unique, so an id always does.)
	for _, dir := range []string{"x1", "x2"} {
		root := filepath.Join(t.TempDir(), dir)
		if err := os.MkdirAll(filepath.Join(root, IndexDir), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := multirepo.RegisterProject(context.Background(), lab.home, multirepo.ProjectEntry{Name: "shared", RootPath: root}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := lab.clean(t, t.TempDir(), "--target", "shared"); err == nil || !strings.Contains(err.Error(), "names 2 projects") {
		t.Errorf("an ambiguous name gave %v", err)
	}
	lab.untouched(t, "alpha")
}

func TestHubCleanerPlansAndAppliesWithTheSameEngine(t *testing.T) {
	lab := newCleanLab(t)
	c := hubCleaner{home: lab.home}
	rows, err := c.Inventory()
	if err != nil || len(rows) != 3 {
		t.Fatalf("inventory: %v, %d rows", err, len(rows))
	}
	for _, r := range rows {
		got := strings.Join(r.Present, ",")
		for _, want := range []string{"claude", "hooks", "ignore", "index", "registry"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s holds %q; want %s among them", r.Name, got, want)
			}
		}
		if r.IndexBytes == 0 {
			t.Errorf("%s: no index size", r.Name)
		}
	}
	// A plan changes nothing.
	plan, err := c.Run([]string{"alpha"}, []string{"claude", "index"}, true)
	if err != nil || len(plan) != 1 || len(plan[0].Actions) == 0 {
		t.Fatalf("plan: %v %+v", err, plan)
	}
	lab.untouched(t, "alpha")
	// Applying it does exactly those parts, to that project.
	done, err := c.Run([]string{"alpha"}, []string{"claude", "index"}, false)
	if err != nil || len(done) != 1 || done[0].Error != "" {
		t.Fatalf("apply: %v %+v", err, done)
	}
	if lab.exists("alpha", IndexDir) || strings.Contains(lab.read(t, "alpha", ".claude/settings.json"), "graphlume hook") {
		t.Error("alpha's index or Claude hook is still there")
	}
	if !lab.registered(t, "alpha") || !hasManagedHooks(lab.roots["alpha"]) {
		t.Error("parts that were not asked for were cleaned")
	}
	lab.untouched(t, "beta")
	if _, err := c.Run([]string{"nobody"}, []string{"index"}, true); err == nil {
		t.Error("an unregistered id was accepted")
	}
	if _, err := c.Run([]string{"beta"}, []string{"bogus"}, true); err == nil {
		t.Error("an unknown part was accepted")
	}
}

// TestCleanGitHooksReportsAFailedRemoval: the hooks part dropped
// UninstallCommitHook's error, so a hook it could not remove was reported as
// nothing to do while it kept running graphlume on every commit. A project
// that is not a Git repository is still nothing to do.
func TestCleanGitHooksReportsAFailedRemoval(t *testing.T) {
	parallelTest(t)
	root := newRepo(t)
	// A directory where the hook file goes cannot be read as a hook.
	if err := os.MkdirAll(filepath.Join(root, ".git", "hooks", postCommitName), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanProjectGitHooks(root, "", false); err == nil {
		t.Error("a hook that could not be removed was not reported")
	}

	if acts, err := cleanProjectGitHooks(t.TempDir(), "", false); err != nil || len(acts) != 0 {
		t.Errorf("not a Git repository: %v, %v; want nothing to do", acts, err)
	}
}

// TestCleanTargetFlag: clean names registered projects with --target, which no
// longer collides with the global --project; --project stays as a deprecated
// alias for one release and the two spellings add up.
func TestCleanTargetFlag(t *testing.T) {
	lab := newCleanLab(t)
	elsewhere := t.TempDir()
	out, err := lab.clean(t, elsewhere, "--target", "alpha")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if lab.exists("alpha", IndexDir) || lab.registered(t, "alpha") {
		t.Errorf("--target alpha did not clean alpha:\n%s", out)
	}
	lab.untouched(t, "gamma")

	// The old spelling still works, says what replaced it, and mixes with --target.
	// A registered name given to the global --project (what the old local flag
	// took) is still read as a project, with a notice.
	rootCmd := NewRoot()
	var buf bytes.Buffer
	rootCmd.SetOut(&buf)
	rootCmd.SetErr(&buf)
	rootCmd.SetArgs([]string{"--quiet", "clean", "--project", "beta", "--yes"})
	err = rootCmd.ExecuteContext(context.Background())
	out = buf.String()
	if err != nil {
		t.Fatalf("--project beta: %v\n%s", err, out)
	}
	if !strings.Contains(out, "--target") {
		t.Errorf("--project should print a deprecation naming --target:\n%s", out)
	}
	if lab.exists("beta", IndexDir) {
		t.Errorf("--project beta did not clean beta:\n%s", out)
	}
	lab.untouched(t, "gamma")

	if _, err := lab.clean(t, elsewhere, "--target", "nobody"); err == nil || !strings.Contains(err.Error(), "--target") {
		t.Errorf("an unknown target should fail naming --target, got %v", err)
	}
}
