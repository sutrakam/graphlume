package indexer

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// gradleProject is a Java project built with Gradle: the build tool that
// runs on the mounted tree itself (a Maven run is given a copy by Run).
var gradleProject = Project{Language: LangJava, Dir: ".", Markers: []string{"build.gradle"}}

// mountSources is the host side of every -v argument.
func mountSources(args []string) []string {
	var out []string
	for i, a := range args {
		if a == "-v" && i+1 < len(args) {
			out = append(out, args[i+1])
		}
	}
	return out
}

// TestRunRefusesDockerJavaWithoutConsent: Gradle or Maven in a container
// still runs the repository's build scripts and plugins, so the container
// runner needs the same yes as the native one. Without it nothing runs.
func TestRunRefusesDockerJavaWithoutConsent(t *testing.T) {
	for _, p := range []Project{gradleProject, {Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}} {
		e, repo, out := dockerJavaFixture(t, false)
		fr := e.Runner.(*fakeRunner)
		_, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, repo, out)
		if !errors.Is(err, ErrRepoBuildNotAllowed) {
			t.Fatalf("%v: err = %v, want ErrRepoBuildNotAllowed", p.Markers, err)
		}
		if n := len(fr.calls()); n != 0 {
			t.Errorf("%v: %d command(s) ran without consent: %v", p.Markers, n, fr.argvs())
		}
	}
}

// TestRunRunsDockerJavaWithConsent: the recorded yes for Java, or
// --allow-repo-build, is what lets the container start.
func TestRunRunsDockerJavaWithConsent(t *testing.T) {
	for name, set := range map[string]func(*Executor){
		"recorded": func(e *Executor) { e.BuildAllowedFor = func(l Language) bool { return l == LangJava } },
		"flag":     func(e *Executor) { e.AllowRepoBuild = true },
	} {
		e, repo, out := dockerJavaFixture(t, false)
		set(e)
		fr := e.Runner.(*fakeRunner)
		_, _ = e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, gradleProject, repo, out)
		ran := false
		for _, c := range fr.calls() {
			if argv := c.Argv(); slices.Contains(argv, "run") && slices.Contains(argv, "img@sha256:x") {
				ran = true
			}
		}
		if !ran {
			t.Errorf("%s: the container was not started with consent given: %v", name, fr.argvs())
		}
	}
}

// TestRunRefusesDockerJavaForAnotherLanguagesConsent: a yes to C++ is not a
// yes to Java, in a container either.
func TestRunRefusesDockerJavaForAnotherLanguagesConsent(t *testing.T) {
	e, repo, out := dockerJavaFixture(t, false)
	e.BuildAllowedFor = func(l Language) bool { return l == LangCPP }
	fr := e.Runner.(*fakeRunner)
	_, err := e.Run(context.Background(), Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, gradleProject, repo, out)
	if !errors.Is(err, ErrRepoBuildNotAllowed) || len(fr.calls()) != 0 {
		t.Fatalf("err = %v, calls = %v", err, fr.argvs())
	}
}

// TestPlanBlocksDockerJavaWithoutConsent: the plan asks for the yes under
// the container runner too, and Execute starts no container without it.
func TestPlanBlocksDockerJavaWithoutConsent(t *testing.T) {
	root := writeRepo(t, map[string]string{"build.gradle": "", "src/A.java": "class A {}"})
	t.Setenv(ToolchainDirEnv, t.TempDir())
	cfg := nativeCfg()
	cfg.RepoRoot = root
	cfg.IndexerRunner = RunnerDocker
	r := newFakeRunner("docker")
	r.handlers["docker"] = func(Command) (Result, error) { return Result{Stdout: []byte("Docker version 27.0.0")}, nil }
	plan, err := NewPlanWith(context.Background(), root, cfg, Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 1 {
		t.Fatalf("steps = %+v, want one Java step", plan.Steps)
	}
	s := plan.Steps[0]
	if !s.Blocked || !s.NeedsBuildConsent {
		t.Fatalf("docker Java without consent: %+v, want blocked, needing build consent", s)
	}
	if !strings.Contains(s.Reason, "--allow-repo-build") || !strings.Contains(s.Reason, "container") {
		t.Errorf("reason %q does not say the build runs in a container and how to agree", s.Reason)
	}
	before := len(r.calls())
	if _, err := Execute(context.Background(), plan, Options{Runner: r}); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.calls()[before:] {
		if slices.Contains(c.Argv(), "run") {
			t.Errorf("Execute ran a container without consent: %v", c.Argv())
		}
	}

	// With the yes recorded for this repository the step is runnable.
	cfg.IndexerRepoBuilds = []config.RepoBuild{config.NewRepoBuild(root, "java")}
	plan, err = NewPlanWith(context.Background(), root, cfg, Options{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	if s := plan.Steps[0]; s.NeedsBuildConsent || strings.Contains(s.Reason, "--allow-repo-build") {
		t.Errorf("docker Java with recorded consent still asks for it: %+v", s)
	}
}

// TestDockerJavaNeverMountsTheCheckoutWritable: a Gradle build writes
// .gradle/ and build/ beside the sources, so it is given a disposable copy
// (an overlay under podman). The checkout is never a writable mount, whether
// or not container_workcopy is set.
func TestDockerJavaNeverMountsTheCheckoutWritable(t *testing.T) {
	for _, workcopy := range []bool{false, true} {
		for _, podman := range []bool{false, true} {
			e, repo, out := dockerJavaFixture(t, podman)
			e.ContainerWorkcopy = workcopy
			cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, gradleProject, "", repo, out, filepath.Join(out, "java.scip"))
			if err != nil {
				t.Fatal(err)
			}
			var work string
			for _, m := range mountSources(cmd.Args) {
				host, rest, _ := strings.Cut(m, ":")
				if rest == "/work" || strings.HasPrefix(rest, "/work:") {
					work = m
				}
				if pathWithin(repo, host) && !strings.HasSuffix(m, ":O") && !strings.HasSuffix(m, ":ro") {
					t.Errorf("workcopy=%v podman=%v: the checkout is mounted writable: %s", workcopy, podman, m)
				}
			}
			switch {
			case work == "":
				t.Errorf("workcopy=%v podman=%v: nothing mounted at /work: %v", workcopy, podman, cmd.Args)
			case podman && work != repo+":/work:O":
				t.Errorf("workcopy=%v podman: /work is %q, want an overlay of the checkout", workcopy, work)
			case !podman && cmd.cleanup == nil:
				t.Errorf("workcopy=%v: the copy mounted at /work is never removed", workcopy)
			}
			if cmd.cleanup != nil {
				cmd.cleanup()
			}
		}
	}
}

// TestDockerJavaHasNoNetworkByDefault: the build runs with --network=none
// and is told to resolve offline unless the user config asks for a network
// (accuracy.indexers.java_network).
func TestDockerJavaHasNoNetworkByDefault(t *testing.T) {
	build := func(p Project, set func(*Executor)) []string {
		t.Helper()
		e, repo, out := dockerJavaFixture(t, false)
		e.ContainerWorkcopy = false
		if set != nil {
			set(e)
		}
		cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, p, "", repo, out, filepath.Join(out, "java.scip"))
		if err != nil {
			t.Fatal(err)
		}
		if cmd.cleanup != nil {
			t.Cleanup(cmd.cleanup)
		}
		return cmd.Args
	}
	maven := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}

	gradle := build(gradleProject, nil)
	if !slices.Contains(gradle, "--network=none") {
		t.Errorf("Gradle container has a network by default: %v", gradle)
	}
	if gradle[len(gradle)-1] != "--offline" {
		t.Errorf("Gradle is not told to resolve offline: %v", gradle)
	}
	mvn := build(maven, nil)
	if !slices.Contains(mvn, "--network=none") || !slices.Contains(mvn, "MAVEN_ARGS=-o") {
		t.Errorf("Maven container has a network by default, or Maven is not offline: %v", mvn)
	}

	// The opt-in is the only thing that gives the container a network.
	for _, p := range []Project{gradleProject, maven} {
		on := build(p, func(e *Executor) { e.JavaNetwork = true })
		if slices.Contains(on, "--network=none") || slices.Contains(on, "--offline") || slices.Contains(on, "MAVEN_ARGS=-o") {
			t.Errorf("%v: java_network did not give the container a network: %v", p.Markers, on)
		}
		for _, a := range on {
			if strings.HasPrefix(a, "--network") || a == "--net" || strings.HasPrefix(a, "--net=") {
				t.Errorf("%v: java_network chose a network of its own: %v", p.Markers, on)
			}
		}
	}

	// java_offline alone gives no network, warmed cache or not.
	if off := build(gradleProject, func(e *Executor) { e.JavaOffline = true }); !slices.Contains(off, "--network=none") {
		t.Errorf("java_offline without java_network has a network: %v", off)
	}
}

// TestDockerJavaOfflineAgainOnceWarmed: with java_network and java_offline
// both set, the network is used until one build has filled the persistent
// cache, and not after.
func TestDockerJavaOfflineAgainOnceWarmed(t *testing.T) {
	e, repo, out := dockerJavaFixture(t, false)
	e.JavaNetwork, e.JavaOffline = true, true
	args := func() []string {
		cmd, err := e.dockerJavaCommand(Installed{Indexer: SCIPJava, Image: "img@sha256:x"}, gradleProject, "", repo, out, filepath.Join(out, "java.scip"))
		if err != nil {
			t.Fatal(err)
		}
		if cmd.cleanup != nil {
			cmd.cleanup()
		}
		return cmd.Args
	}
	if a := args(); slices.Contains(a, "--network=none") {
		t.Fatalf("cold cache with java_network: no network: %v", a)
	}
	if err := MarkJVMHomeWarmed(); err != nil {
		t.Fatal(err)
	}
	if a := args(); !slices.Contains(a, "--network=none") {
		t.Fatalf("warmed cache with java_offline: still has a network: %v", a)
	}
}

// TestPlanCarriesJavaNetworkFromUserConfig: the opt-in reaches the Executor
// from the user config and nowhere else.
func TestPlanCarriesJavaNetworkFromUserConfig(t *testing.T) {
	root := writeRepo(t, map[string]string{"build.gradle": "", "src/A.java": "class A {}"})
	t.Setenv(ToolchainDirEnv, t.TempDir())
	r := newFakeRunner("docker")
	r.handlers["docker"] = func(Command) (Result, error) { return Result{Stdout: []byte("Docker version 27.0.0")}, nil }
	for _, on := range []bool{false, true} {
		cfg := nativeCfg()
		cfg.RepoRoot = root
		cfg.IndexerRunner = RunnerDocker
		cfg.IndexerJavaNetwork = on
		cfg.IndexerRepoBuilds = []config.RepoBuild{config.NewRepoBuild(root, "java")}
		plan, err := NewPlanWith(context.Background(), root, cfg, Options{Runner: r})
		if err != nil {
			t.Fatal(err)
		}
		if plan.JavaNetwork != on {
			t.Errorf("plan.JavaNetwork = %v, want %v", plan.JavaNetwork, on)
		}
		adv := plan.Steps[0].Advisory
		if on == strings.Contains(adv, "java_network") {
			t.Errorf("java_network=%v: advisory %q", on, adv)
		}
	}
}

// TestSetupAsksForTheBuildInAContainer: guided setup asks the consent
// question for Java that already runs in a container, says the build runs
// there, and offers the pinned image rather than the native release.
func TestSetupAsksForTheBuildInAContainer(t *testing.T) {
	pin, _ := PinFor(LangJava)
	plan := Plan{
		RepoRoot:   t.TempDir(),
		Runner:     RunnerNative,
		Containers: map[Language]bool{LangJava: true},
		Steps: []Step{{
			Project:           Project{Language: LangJava, Dir: ".", Markers: []string{"build.gradle"}},
			Pin:               pin,
			Blocked:           true,
			NeedsBuildConsent: true,
			Reason:            "indexing Java runs the repository's own Maven or Gradle build, in a container here",
		}},
	}
	items := SetupItems(plan, SetupEnv{GOOS: "darwin", LookPath: func(string) (string, error) { return "", errors.New("no") }})
	if len(items) != 1 {
		t.Fatalf("items = %+v, want the one consent question", items)
	}
	it := items[0]
	if it.Kind != SetupBuildConsent || !it.RunsRepoBuild() || it.DefaultYes {
		t.Errorf("not a consent question that defaults to no: %+v", it)
	}
	if !strings.Contains(it.Question, "Gradle") || !strings.Contains(it.Question, "in a container") {
		t.Errorf("question %q", it.Question)
	}
	if it.Install == nil || !strings.Contains(it.Install.Ref, pin.ImageDigest) {
		t.Errorf("install = %+v, want the pinned image", it.Install)
	}
	if notes := strings.Join(it.Notes, " "); !strings.Contains(notes, "java_network") || !strings.Contains(notes, "trust") {
		t.Errorf("notes = %v", it.Notes)
	}
}
