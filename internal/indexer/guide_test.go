package indexer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/security"
)

func writeTree(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A Visual Studio solution with no .cs file beneath it is not a C# project,
// and C/C++ and Python sources with no marker are counted.
func TestDetectSolutionAndLooseSources(t *testing.T) {
	dir := writeTree(t, "neo/doom.sln", "neo/SConstruct", "neo/a.cpp", "neo/a.h", "tools/x.py")
	projects, sources, err := detect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 0 {
		t.Fatalf("projects = %v, want none", projects)
	}
	if sources[LangCPP] != 2 || sources[LangPython] != 1 {
		t.Fatalf("sources = %v", sources)
	}
	dir = writeTree(t, "App.sln", "src/Program.cs")
	projects, err = Detect(context.Background(), dir)
	if err != nil || len(projects) != 1 || projects[0].Language != LangCSharp {
		t.Fatalf("a solution with C# beneath it: %v, %v", projects, err)
	}
}

func TestFindCBuildShallowestFirst(t *testing.T) {
	dir := writeTree(t, "neo/SConstruct", "neo/openal/docs/Makefile")
	b := FindCBuild(dir, ".")
	if b.System != "scons" || b.Dir != "neo" {
		t.Fatalf("FindCBuild = %+v", b)
	}
	if b := FindCBuild(writeTree(t, "x.c"), "."); b.System != "" {
		t.Fatalf("no build file: %+v", b)
	}
}

func TestSetupItemsKindsAndDefaults(t *testing.T) {
	plan := Plan{
		RepoRoot: writeTree(t, "CMakeLists.txt"),
		Accuracy: config.AccuracyAuto, ProvisionPolicy: config.ProvisionPrompt,
		Steps: []Step{
			{Project: Project{Language: LangPython, Dir: "."}, Pin: mustPin(t, LangPython), Indexer: SCIPPython, NeedsProvision: true},
			{Project: Project{Language: LangCSharp, Dir: "."}, Pin: mustPin(t, LangCSharp), Indexer: SCIPDotnet,
				MissingTools: []Tool{ToolDotnet}, Blocked: true},
			{Project: Project{Language: LangCPP, Dir: ".", Markers: []string{"CMakeLists.txt"}}, Pin: mustPin(t, LangCPP), Blocked: true},
		},
	}
	env := SetupEnv{GOOS: "darwin", Home: "/h", LookPath: func(n string) (string, error) {
		if n == "brew" || n == "cmake" {
			return "/x/" + n, nil
		}
		return "", errors.New("no")
	}}
	items := SetupItems(plan, env)
	byKey := map[string]SetupItem{}
	for _, it := range items {
		byKey[it.Key] = it
	}
	if it := byKey["indexer:scip-python"]; it.Kind != SetupIndexer || !it.DefaultYes || it.Install == nil {
		t.Errorf("scip-python offer: %+v", it)
	}
	if it := byKey["toolchain:dotnet"]; it.DefaultYes || strings.Join(it.Commands[0], " ") != "brew install --cask dotnet-sdk" {
		t.Errorf(".NET SDK offer: %+v", it)
	}
	if it := byKey["indexer:scip-dotnet"]; it.After != "toolchain:dotnet" || !it.DefaultYes || it.Kind != SetupIndexer {
		t.Errorf("scip-dotnet offer: %+v", it)
	}
	var build SetupItem
	for _, it := range items {
		if it.Kind == SetupRepoBuild {
			build = it
		}
	}
	if build.DefaultYes || len(build.Prereq) != 0 || !strings.Contains(strings.Join(build.Commands[0], " "), "CMAKE_EXPORT_COMPILE_COMMANDS=ON") {
		t.Errorf("CMake offer: %+v", build)
	}
	// Off macOS no Homebrew command is offered for a toolchain.
	env.GOOS = "linux"
	for _, it := range SetupItems(plan, env) {
		if it.Key == "toolchain:dotnet" && (len(it.Commands) != 0 || !strings.Contains(it.Manual, "dotnet.microsoft.com")) {
			t.Errorf("linux .NET SDK offer: %+v", it)
		}
	}
}

func TestSetupItemsGoModDownload(t *testing.T) {
	dir := writeTree(t, "go.mod")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n\nrequire rsc.io/quote v1.5.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := Plan{
		RepoRoot: dir,
		Steps: []Step{
			{Project: Project{Language: LangGo, Dir: ".", Markers: []string{"go.mod"}}},
		},
	}
	env := SetupEnv{
		GOOS: "darwin",
		LookPath: func(n string) (string, error) {
			if n == "go" {
				return "/usr/bin/go", nil
			}
			return "", errors.New("no")
		},
	}
	items := SetupItems(plan, env)
	if len(items) != 1 {
		t.Fatalf("items = %+v, want 1 for go mod download", items)
	}
	it := items[0]
	if it.Kind != SetupFetch || !it.DefaultYes || len(it.Commands) != 1 || strings.Join(it.Commands[0], " ") != "go mod download" {
		t.Errorf("go mod download offer: %+v", it)
	}
}

// TestSetupItemsJavaDocker: Java was offered only a JDK and Maven, which never
// made it work (scip-java is installed only as a container image), or a
// command to set the runner for every language. With a Docker daemon
// answering it is offered a container for Java alone; without one, what to
// start or install, and no question.
func TestSetupItemsJavaDocker(t *testing.T) {
	javaPlan := func(dockerRunning bool) Plan {
		tc := Toolchain{Tools: map[Tool]ToolStatus{ToolDocker: {Tool: ToolDocker, Present: dockerRunning}}}
		return Plan{
			RepoRoot:  t.TempDir(),
			Runner:    RunnerNative,
			Toolchain: tc,
			Steps: []Step{{
				Project:      Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}},
				MissingTools: []Tool{ToolJava, ToolMaven},
				Blocked:      true,
				Reason:       "java, mvn are not installed",
			}},
		}
	}
	lookPath := func(has ...string) func(string) (string, error) {
		return func(n string) (string, error) {
			for _, h := range has {
				if n == h {
					return "/usr/local/bin/" + n, nil
				}
			}
			return "", errors.New("no")
		}
	}
	only := func(t *testing.T, items []SetupItem) SetupItem {
		t.Helper()
		if len(items) != 1 || items[0].Key != "container:java" {
			t.Fatalf("want only the Java container offer, got: %+v", items)
		}
		return items[0]
	}

	// With Docker running the offer can be taken, and the yes to the build
	// is a second question that waits for it.
	both := SetupItems(javaPlan(true), SetupEnv{GOOS: "darwin", LookPath: lookPath("docker")})
	if len(both) != 2 || both[1].Kind != SetupBuildConsent || both[1].After != "container:java" || both[1].DefaultYes ||
		!strings.Contains(both[1].Question, "in a container") {
		t.Fatalf("want the container offer, then the build consent that waits for it, got: %+v", both)
	}
	running := only(t, both[:1])
	if running.Kind != SetupContainer || running.Install == nil || !running.DefaultYes ||
		!strings.Contains(running.Question, "Index Java in a container") {
		t.Errorf("with Docker running: %+v", running)
	}
	if !strings.Contains(strings.Join(running.Notes, " "), "Only Java runs in the container") {
		t.Errorf("the offer does not say other languages are unaffected: %v", running.Notes)
	}

	stopped := only(t, SetupItems(javaPlan(false), SetupEnv{GOOS: "darwin", LookPath: lookPath("docker")}))
	if stopped.Question != "" || !strings.Contains(strings.Join(stopped.Notes, " "), "start Docker Desktop") ||
		!strings.Contains(stopped.Missing, "a JDK (java) and Maven (mvn)") {
		t.Errorf("with Docker installed but stopped: %+v", stopped)
	}

	none := only(t, SetupItems(javaPlan(false), SetupEnv{GOOS: "darwin", LookPath: lookPath()}))
	if none.Question != "" || !strings.Contains(strings.Join(none.Notes, " "), "install Docker") ||
		!strings.Contains(strings.Join(none.Notes, " "), "adoptium.net") {
		t.Errorf("without Docker: %+v", none)
	}

	inContainer := javaPlan(true)
	inContainer.Containers = map[Language]bool{LangJava: true}
	for _, it := range SetupItems(inContainer, SetupEnv{GOOS: "darwin", LookPath: lookPath("docker")}) {
		if it.Key == "container:java" {
			t.Errorf("offered a container to Java that already runs in one: %+v", it)
		}
	}
}

// TestAndroidIsNotSentToInstallAnything: four Android Gradle projects were
// offered a JDK, Maven and the container runner, none of which index Android.
func TestAndroidIsNotSentToInstallAnything(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "AndroidManifest.xml"), []byte("<manifest/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build.gradle"), []byte("plugins { id 'com.android.application' }"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := Plan{RepoRoot: root, Runner: RunnerNative}
	step := planStep(context.Background(), Project{Language: LangJava, Dir: ".", Markers: []string{"build.gradle"}},
		plan, config.Config{}, nil, &Provisioner{Runner: ExecRunner{}}, Options{}, nil)
	if !step.Blocked || !strings.HasPrefix(step.Reason, "Android") || len(step.MissingTools) != 0 {
		t.Fatalf("Android step = blocked %v, reason %q, missing %v; want blocked as Android before any tool check",
			step.Blocked, step.Reason, step.MissingTools)
	}
	if items := SetupItems(Plan{RepoRoot: root, Steps: []Step{step}}, SetupEnv{LookPath: func(string) (string, error) { return "/x", nil }}); len(items) != 0 {
		t.Errorf("Android got offers: %+v", items)
	}
}

// TestJavaIsOfferedNativelyWhenTheJDKIsHere: with a JDK and Maven present,
// Java is offered scip-java on them, asked once for the repository, before any
// container; the yes is to running the repository's build.
func TestJavaIsOfferedNativelyWhenTheJDKIsHere(t *testing.T) {
	pin, _ := PinFor(LangJava)
	tc := Toolchain{Tools: map[Tool]ToolStatus{
		ToolJava:   {Tool: ToolJava, Present: true, Path: "/jdk/bin/java"},
		ToolMaven:  {Tool: ToolMaven, Present: true, Path: "/opt/homebrew/bin/mvn"},
		ToolDocker: {Tool: ToolDocker, Present: true},
	}}
	plan := Plan{RepoRoot: t.TempDir(), Runner: RunnerNative, Toolchain: tc, Steps: []Step{{
		Project: Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}, Pin: pin, Indexer: pin.Indexer,
		Blocked: true, NeedsBuildConsent: true,
	}}}
	items := SetupItems(plan, SetupEnv{GOOS: "darwin", LookPath: func(n string) (string, error) { return "/usr/local/bin/" + n, nil }})
	if len(items) != 1 {
		t.Fatalf("want one offer, got %+v", items)
	}
	it := items[0]
	if it.Kind != SetupBuildConsent || it.DefaultYes || it.Install == nil || it.Install.Pin.Channel != ChannelStandaloneRelease {
		t.Fatalf("want a build-consent offer installing the release, default no: %+v", it)
	}
	notes := strings.Join(it.Notes, " ")
	for _, want := range []string{"Maven build", "the JDK at /jdk", "Asked once for this repository"} {
		if !strings.Contains(it.Question+" "+notes, want) {
			t.Errorf("offer lacks %q: %q / %q", want, it.Question, notes)
		}
	}
}

// TestJavaConsentIsRememberedPerRepository: the plan does not ask again for a
// repository the user agreed to, and still asks for any other.
func TestJavaConsentIsRememberedPerRepository(t *testing.T) {
	root := t.TempDir()
	r := newFakeRunner("java", "mvn", "scip-java")
	tc := Probe(context.Background(), r, nil, ToolJava, ToolMaven)
	plan := Plan{RepoRoot: root, Runner: RunnerNative, Toolchain: tc}
	proj := Project{Language: LangJava, Dir: ".", Markers: []string{"pom.xml"}}
	prov := &Provisioner{Runner: r, RunnerKind: RunnerNative}

	found := map[Indexer]Installed{}
	asked := planStep(context.Background(), proj, plan, config.Config{RepoRoot: root}, nil, prov, Options{}, found)
	if !asked.Blocked || !asked.NeedsBuildConsent {
		t.Fatalf("without consent: %+v, want blocked for consent", asked)
	}
	agreed := config.Config{RepoRoot: root, IndexerRepoBuilds: []config.RepoBuild{config.NewRepoBuild(root, "java")}}
	step := planStep(context.Background(), proj, plan, agreed, nil, prov, Options{}, found)
	if step.Blocked || step.NeedsBuildConsent {
		t.Fatalf("with consent for this repository: %+v, want runnable", step)
	}
	other := config.Config{RepoRoot: root, IndexerRepoBuilds: []config.RepoBuild{config.NewRepoBuild(t.TempDir(), "java")}}
	if s := planStep(context.Background(), proj, plan, other, nil, prov, Options{}, found); !s.NeedsBuildConsent {
		t.Errorf("consent for another repository was applied here: %+v", s)
	}
}

func TestRustSetupOffersRustupWhenPresentAndThePinOtherwise(t *testing.T) {
	// SetupItems offers nothing under GRAPHLUME_OFFLINE; pin it so the test
	// does not depend on how the suite is invoked.
	t.Setenv(security.OfflineEnv, "")
	pin := Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Version: "2026-11-16", Binary: "rust-analyzer",
		Channel: ChannelStandaloneRelease, ReleaseURL: "https://example.invalid/ra.gz",
		ReleaseSHA256: strings.Repeat("a", 64), ReleaseArchive: ArchiveGz}
	plan := Plan{
		RepoRoot: writeTree(t, "Cargo.toml"), Accuracy: config.AccuracyAuto, ProvisionPolicy: config.ProvisionPrompt,
		Steps: []Step{{Project: Project{Language: LangRust, Dir: ".", Markers: []string{"Cargo.toml"}},
			Pin: pin, Indexer: SCIPRustAnalyzer, NeedsProvision: true}},
	}
	env := func(has ...string) SetupEnv {
		return SetupEnv{GOOS: "linux", Home: "/h", LookPath: func(n string) (string, error) {
			if slices.Contains(has, n) {
				return "/x/" + n, nil
			}
			return "", errors.New("no")
		}}
	}
	with := SetupItems(plan, env("rustup"))
	if len(with) != 1 || with[0].Key != "toolchain:rust" || strings.Join(with[0].Commands[0], " ") != "rustup component add rust-analyzer" {
		t.Errorf("with rustup: %+v, want the rustup component", with)
	}
	without := SetupItems(plan, env())
	if len(without) != 1 || without[0].Key != "indexer:rust-analyzer" || without[0].Install == nil {
		t.Errorf("without rustup: %+v, want the pinned download", without)
	}
}

// The answer to "can this machine prove its code with no network" must not
// become yes because downloads are forbidden.
func TestOfflineGapsIgnoreTheDownloadBan(t *testing.T) {
	plan := Plan{
		RepoRoot: writeTree(t, "pyproject.toml"), Accuracy: config.AccuracyAuto, ProvisionPolicy: config.ProvisionPrompt,
		Steps:        []Step{{Project: Project{Language: LangPython, Dir: "."}, Pin: mustPin(t, LangPython), Indexer: SCIPPython, NeedsProvision: true}},
		Restrictions: security.Restrictions{DownloadsForbiddenBy: "policy"},
	}
	env := SetupEnv{GOOS: "linux", Home: "/h"}
	for _, it := range SetupItems(plan, env) {
		if it.Key == "indexer:scip-python" {
			t.Fatal("SetupItems offered a download while downloads are forbidden")
		}
	}
	gaps := OfflineGaps(plan, env)
	if len(gaps) != 1 || gaps[0].Key != "indexer:scip-python" {
		t.Fatalf("gaps = %+v", gaps)
	}
	plan.Steps = nil
	if gaps := OfflineGaps(plan, env); len(gaps) != 0 {
		t.Fatalf("no languages, gaps %+v", gaps)
	}
}
