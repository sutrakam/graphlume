package indexer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// forbidBuilds is what allow_repo_build: false in the OS policy resolves to.
var forbidBuilds = security.Restrictions{RepoBuildForbiddenBy: "OS policy /etc/graphlume/policy.json"}

// TestRunRefusesDockerJavaWhenBuildsAreForbidden: Maven or Gradle in a
// container still runs the repository's build scripts and plugins, so
// allow_repo_build: false refuses it as it refuses the native build, whatever
// --allow-repo-build or the recorded consent say.
func TestRunRefusesDockerJavaWhenBuildsAreForbidden(t *testing.T) {
	e, repo, out := dockerJavaFixture(t, false)
	e.Restrictions = forbidBuilds
	e.AllowRepoBuild = true
	e.BuildAllowedFor = func(Language) bool { return true }
	fr := e.Runner.(*fakeRunner)
	_, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: "img@sha256:x"},
		Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}, repo, out)
	if !errors.Is(err, ErrRepoBuildNotAllowed) {
		t.Fatalf("err = %v, want ErrRepoBuildNotAllowed", err)
	}
	if !strings.Contains(err.Error(), forbidBuilds.RepoBuildForbiddenBy) {
		t.Errorf("err = %v, want it to name the layer that forbids builds", err)
	}
	if n := len(fr.calls()); n != 0 {
		t.Errorf("%d command(s) ran under allow_repo_build: false: %v", n, fr.argvs())
	}
}

// TestRunRestrictionBeatsFlagAndConsent: an Executor assembled by any route,
// with the flag on and every language agreed to, still runs no repository
// build while a layer forbids them, and Rust stays in its safe mode.
func TestRunRestrictionBeatsFlagAndConsent(t *testing.T) {
	for _, lang := range []Language{LangCPP, LangCSharp, LangJava} {
		fr := newFakeRunner("scip-clang", "scip-dotnet", "scip-java", "mvn", "java")
		e := &Executor{Runner: fr, RunnerKind: RunnerNative, Restrictions: forbidBuilds,
			AllowRepoBuild: true, BuildAllowedFor: func(Language) bool { return true }}
		_, err := e.Run(context.Background(), Installed{Path: "/usr/bin/true"}, Project{Language: lang, Dir: "."}, t.TempDir(), t.TempDir())
		if !errors.Is(err, ErrRepoBuildNotAllowed) {
			t.Errorf("%s: err = %v, want ErrRepoBuildNotAllowed", lang, err)
		}
		if n := len(fr.calls()); n != 0 {
			t.Errorf("%s: %d command(s) ran under allow_repo_build: false", lang, n)
		}
	}
	e := &Executor{Restrictions: forbidBuilds, AllowRepoBuild: true, BuildAllowedFor: func(Language) bool { return true }}
	if e.buildAllowed(LangRust) {
		t.Error("Rust build scripts and macros were allowed under allow_repo_build: false")
	}
}

// TestPlanAppliesRestrictionsItself: the root command clamps
// --allow-repo-build, but the plan must not depend on that. A caller that
// passes the raw flag still gets no runnable repository build while the
// restrictions forbid one.
func TestPlanAppliesRestrictionsItself(t *testing.T) {
	root := writeRepo(t, map[string]string{
		"compile_commands.json": "[]",
		"app/App.csproj":        "<Project/>",
		"svc/pom.xml":           "<project/>",
		"rs/Cargo.toml":         "[package]\nname = \"a\"\n",
	})
	cfg := nativeCfg()
	cfg.RepoRoot = root
	cfg.Restrictions = forbidBuilds
	cfg.IndexerRepoBuilds = []config.RepoBuild{{Path: root, Languages: []string{"cpp", "csharp", "java", "rust"}}}
	r := newFakeRunner("scip-clang", "scip-dotnet", "dotnet", "scip-java", "java", "mvn", "rust-analyzer", "cargo")
	plan, err := NewPlanWith(context.Background(), root, cfg, Options{Runner: r, AllowRepoBuild: true})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[Language]bool{}
	for _, s := range plan.Steps {
		seen[s.Project.Language] = true
		switch s.Project.Language {
		case LangCPP, LangCSharp, LangJava:
			if !s.Blocked {
				t.Errorf("%s: runnable under allow_repo_build: false with the raw flag: %+v", s.Project.Language, s)
			}
			if !strings.Contains(s.Reason, forbidBuilds.RepoBuildForbiddenBy) {
				t.Errorf("%s: reason %q does not name the layer that forbids builds", s.Project.Language, s.Reason)
			}
		case LangRust:
			if s.Blocked || len(s.Notes) == 0 || !strings.Contains(s.Notes[0], "build scripts and procedural macros are not run") {
				t.Errorf("rust: want safe mode under allow_repo_build: false, got %+v", s)
			}
		}
	}
	for _, l := range []Language{LangCPP, LangCSharp, LangJava, LangRust} {
		if !seen[l] {
			t.Errorf("no %s step planned: %+v", l, plan.Steps)
		}
	}
}

// TestPlanRefusesDockerJavaWhenBuildsAreForbidden: the container route is
// not a way around allow_repo_build: false.
func TestPlanRefusesDockerJavaWhenBuildsAreForbidden(t *testing.T) {
	root := writeRepo(t, map[string]string{"pom.xml": "<project/>", "src/A.java": "class A {}"})
	t.Setenv(ToolchainDirEnv, t.TempDir())
	cfg := nativeCfg()
	cfg.RepoRoot = root
	cfg.IndexerRunner = RunnerDocker
	cfg.Restrictions = forbidBuilds
	r := newFakeRunner("docker")
	r.handlers["docker"] = func(Command) (Result, error) { return Result{Stdout: []byte("Docker version 27.0.0")}, nil }
	plan, err := NewPlanWith(context.Background(), root, cfg, Options{Runner: r, AllowRepoBuild: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 1 {
		t.Fatalf("steps = %+v, want one Java step", plan.Steps)
	}
	s := plan.Steps[0]
	if !s.Blocked || !strings.Contains(s.Reason, forbidBuilds.RepoBuildForbiddenBy) {
		t.Fatalf("docker Java under allow_repo_build: false: %+v, want blocked naming the layer", s)
	}
	if s.NeedsBuildConsent || strings.Contains(s.Reason, "--allow-repo-build") {
		t.Errorf("a forbidden build is offered as a consent question: %+v", s)
	}
	before := len(r.calls())
	if _, err := Execute(context.Background(), plan, Options{Runner: r, AllowRepoBuild: true}); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.calls()[before:] {
		if strings.Contains(strings.Join(c.Argv(), " "), "run") {
			t.Errorf("Execute ran a container under allow_repo_build: false: %v", c.Argv())
		}
	}
}

// TestExecuteRefusesATamperedPlanWhenBuildsAreForbidden: Execute rebuilds
// consent from the plan, so a plan whose steps were made runnable and whose
// consent was filled in by hand still runs nothing while the restrictions
// it carries forbid repository builds.
func TestExecuteRefusesATamperedPlanWhenBuildsAreForbidden(t *testing.T) {
	root := writeRepo(t, map[string]string{"compile_commands.json": "[]"})
	r := newFakeRunner()
	r.install("scip-clang")
	plan, err := NewPlanWith(context.Background(), root, nativeCfg(), Options{Runner: r, AllowRepoBuild: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Runnable()) != 1 {
		t.Fatalf("setup: want one runnable C++ step, got %+v", plan.Steps)
	}
	plan.Restrictions = forbidBuilds
	plan.AllowRepoBuild = true
	plan.BuildConsent = map[Language]bool{LangCPP: true}
	before := len(r.calls())
	res, _ := Execute(context.Background(), plan, Options{Runner: r, AllowRepoBuild: true})
	for _, c := range r.calls()[before:] {
		if strings.Contains(strings.Join(c.Args, " "), "--index-output-path") {
			t.Errorf("scip-clang ran under allow_repo_build: false: %v", c.Argv())
		}
	}
	if len(res.Indexes) != 0 {
		t.Errorf("an index was produced under allow_repo_build: false: %+v", res.Indexes)
	}
}
