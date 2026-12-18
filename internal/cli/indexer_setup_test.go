package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/indexer"
)

// fakeSetupRunner stands in for brew, dotnet, cmake and bear: it records what
// would run and, for cmake, writes the compilation database a configure
// would. Nothing is installed.
type fakeSetupRunner struct {
	tools map[string]bool
	ran   []string
	fail  map[string]bool
}

func (f *fakeSetupRunner) LookPath(name string) (string, error) {
	if f.tools[name] {
		return "/fake/" + name, nil
	}
	return "", errors.New("not found")
}

func (f *fakeSetupRunner) Run(_ context.Context, dir string, argv []string, _ io.Writer) error {
	f.ran = append(f.ran, strings.Join(argv, " "))
	if f.fail[argv[0]] {
		return errors.New("exit status 1")
	}
	if argv[0] == "cmake" {
		for i, a := range argv {
			if a == "-B" && i+1 < len(argv) {
				if err := os.MkdirAll(argv[i+1], 0o700); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(argv[i+1], "compile_commands.json"), []byte("[]"), 0o600)
			}
		}
	}
	if argv[0] == "bear" {
		return os.WriteFile(filepath.Join(dir, "compile_commands.json"), []byte("[]"), 0o600)
	}
	return nil
}

type setupHarness struct {
	t         *testing.T
	runner    *fakeSetupRunner
	provision []string
	cfgPath   string
}

// newSetupHarness isolates PATH, HOME and the user config, and replaces the
// terminal check, the command runner and the indexer download.
func newSetupHarness(t *testing.T, interactive bool, tools ...string) *setupHarness {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	h := &setupHarness{t: t, runner: &fakeSetupRunner{tools: map[string]bool{}, fail: map[string]bool{}}}
	for _, tool := range tools {
		h.runner.tools[tool] = true
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\necho v22.0.0\n"), 0o700); err != nil { //nolint:gosec // test stand-in executable
		t.Fatal(err)
	}
	// PATH holds only the stand-ins: a toolchain the machine happens to have
	// (GitHub's Ubuntu image ships the .NET SDK in /usr/bin) must not change
	// what setup offers. The stand-ins name /bin/sh directly.
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
	h.cfgPath = filepath.Join(cfgHome, "config.yml")

	oldI, oldR, oldP, oldG := setupInteractive, newSetupRunner, setupProvision, setupGOOS
	t.Cleanup(func() { setupInteractive, newSetupRunner, setupProvision, setupGOOS = oldI, oldR, oldP, oldG })
	setupInteractive = func() bool { return interactive }
	newSetupRunner = func() setupRunner { return h.runner }
	setupGOOS = "darwin"
	setupProvision = func(_ context.Context, _ indexer.Plan, ins []indexer.Install, _ indexer.Options) ([]indexer.Installed, []indexer.ProvisionFailure) {
		var done []indexer.Installed
		for _, in := range ins {
			h.provision = append(h.provision, string(in.Indexer))
			done = append(done, indexer.Installed{Indexer: in.Indexer, Version: in.Pin.Version})
		}
		return done, nil
	}
	return h
}

func (h *setupHarness) run(dir, input string, yes, allowBuild bool) string {
	h.t.Helper()
	cfg, err := config.Load(dir)
	if err != nil {
		h.t.Fatal(err)
	}
	g := &Global{cfg: cfg}
	var out bytes.Buffer
	runGuidedSetup(context.Background(), g, strings.NewReader(input), &out, yes, allowBuild)
	return out.String()
}

func pythonRepo(t *testing.T) string {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n", "app.py": "def f():\n    return 1\n"})
	return dir
}

func csharpRepo(t *testing.T) string {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"App.csproj": "<Project/>\n", "Program.cs": "class P {}\n"})
	return dir
}

func cmakeRepo(t *testing.T) string {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"CMakeLists.txt": "project(x)\n", "main.cpp": "int main() { return 0; }\n"})
	return dir
}

func goRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.22\n\nrequire rsc.io/quote v1.5.2\n",
		"main.go": "package main\nfunc main() {}\n",
	})
	return dir
}

func TestSetupGoModDownload(t *testing.T) {
	h := newSetupHarness(t, true, "go")
	out := h.run(goRepo(t), "\n", false, false)
	mustContain(t, out, "go mod download", "[Y/n]")
	if len(h.runner.ran) != 1 || h.runner.ran[0] != "go mod download" {
		t.Fatalf("ran %v, want [go mod download]", h.runner.ran)
	}
}

// In a repository with multiple Go modules, setup asks ONCE and runs download across all of them.
func TestSetupMultiGoModDownloadBatched(t *testing.T) {
	h := newSetupHarness(t, true, "go")
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"svc1/go.mod":  "module example.com/svc1\ngo 1.22\nrequire rsc.io/quote v1.5.2\n",
		"svc1/main.go": "package main\nfunc main() {}\n",
		"svc2/go.mod":  "module example.com/svc2\ngo 1.22\nrequire rsc.io/quote v1.5.2\n",
		"svc2/main.go": "package main\nfunc main() {}\n",
		"svc3/go.mod":  "module example.com/svc3\ngo 1.22\nrequire rsc.io/quote v1.5.2\n",
		"svc3/main.go": "package main\nfunc main() {}\n",
	})
	out := h.run(dir, "\n", false, false)
	mustContain(t, out, "Run `go mod download` across 3 Go modules", "built-in go/types")
	// Must run go mod download 3 times (once per module), but asked only ONCE.
	if len(h.runner.ran) != 3 {
		t.Fatalf("ran %v, want 3 go mod download executions", h.runner.ran)
	}
}

func TestSetupGoModDownloadNonInteractive(t *testing.T) {
	h := newSetupHarness(t, false, "go")
	out := h.run(goRepo(t), "", true, false)
	if len(h.runner.ran) != 1 || h.runner.ran[0] != "go mod download" {
		t.Fatalf("--yes ran %v, want [go mod download]\n%s", h.runner.ran, out)
	}
}

func mustContain(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

// A pinned, verified indexer is offered with a default of yes: Enter installs.
func TestSetupPinnedIndexerDefaultsToYes(t *testing.T) {
	h := newSetupHarness(t, true)
	out := h.run(pythonRepo(t), "\n", false, false)
	mustContain(t, out, "Missing:", "scip-python", "From:", "npm registry", "Size:", "[Y/n]", "Installed scip-python")
	if len(h.provision) != 1 || h.provision[0] != "scip-python" {
		t.Fatalf("provisioned %v, want scip-python", h.provision)
	}
}

// A toolchain defaults to no: Enter installs nothing and the answer is
// remembered in the user config, not in the repository. The next run at a
// terminal offers it again with no as the default; without a terminal it is
// skipped until --ask-again.
func TestSetupToolchainDefaultsToNoAndIsRemembered(t *testing.T) {
	h := newSetupHarness(t, true, "brew")
	dir := csharpRepo(t)
	out := h.run(dir, "\n", false, false)
	mustContain(t, out, "the .NET SDK (dotnet)", "brew install --cask dotnet-sdk", "about 220 MB", "[y/N]", "Remembered in")
	if len(h.runner.ran) != 0 {
		t.Fatalf("ran %v after a default no", h.runner.ran)
	}
	b, err := os.ReadFile(h.cfgPath)
	if err != nil || !strings.Contains(string(b), "toolchain:dotnet") {
		t.Fatalf("decline not remembered in user config: %v\n%s", err, b)
	}
	if _, err := os.Stat(filepath.Join(dir, config.RepoConfigName)); err == nil {
		t.Fatal("setup wrote into the repository's config")
	}

	// At a terminal it is offered again, default no: Enter keeps the no.
	h.runner.ran = nil
	out = h.run(dir, "\n", true, true)
	mustContain(t, out, "You declined this before; Enter keeps it skipped.", "[y/N]")
	if len(h.runner.ran) != 0 {
		t.Fatalf("Enter at a re-offer ran %v; --yes and --allow-repo-build must not override an earlier no", h.runner.ran)
	}
	if b, _ := os.ReadFile(h.cfgPath); !strings.Contains(string(b), "toolchain:dotnet") {
		t.Fatalf("Enter at a re-offer forgot the no:\n%s", b)
	}

	// Without a terminal: not asked, and nothing runs.
	setupInteractive = func() bool { return false }
	out = h.run(dir, "y\ny\n", false, false)
	mustContain(t, out, "you declined it before", "--ask-again")
	if strings.Contains(out, "[y/N]") || len(h.runner.ran) != 0 {
		t.Fatalf("a remembered decline was asked again without a terminal (ran %v):\n%s", h.runner.ran, out)
	}
	setupInteractive = func() bool { return true }

	// --ask-again forgets it.
	cmd := newIndexersInstallCmd(&Global{})
	cmd.SetArgs([]string{"--ask-again"})
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	mustContain(t, buf.String(), "Forgot 1 declined setup answer")
	out = h.run(dir, "\n", false, false)
	mustContain(t, out, "[y/N]")
	if strings.Contains(out, "You declined this before") {
		t.Fatalf("--ask-again left the earlier no in place:\n%s", out)
	}
}

// A typed yes at a re-offer carries it out and forgets the earlier no.
func TestSetupDeclinedOfferTypedYesForgetsTheNo(t *testing.T) {
	h := newSetupHarness(t, true, "brew")
	dir := csharpRepo(t)
	h.run(dir, "n\n", false, false)
	out := h.run(dir, "y\n", false, false)
	mustContain(t, out, "You declined this before")
	if len(h.runner.ran) == 0 {
		t.Fatalf("a typed yes at the re-offer ran nothing:\n%s", out)
	}
	if b, _ := os.ReadFile(h.cfgPath); strings.Contains(string(b), "toolchain:dotnet") {
		t.Fatalf("a typed yes left the earlier no in the user config:\n%s", b)
	}
}

// Yes to the toolchain runs the Homebrew command, then offers the indexer that
// depends on it, and provisions it.
func TestSetupToolchainYesThenDependentIndexer(t *testing.T) {
	h := newSetupHarness(t, true, "brew")
	out := h.run(csharpRepo(t), "y\ny\n", false, false)
	want := []string{"brew install --cask dotnet-sdk"}
	if strings.Join(h.runner.ran, "|") != strings.Join(want, "|") {
		t.Fatalf("ran %v, want %v\n%s", h.runner.ran, want, out)
	}
	if len(h.provision) != 1 || h.provision[0] != "scip-dotnet" {
		t.Errorf("provisioned %v, want [scip-dotnet]", h.provision)
	}
	mustContain(t, out, "Installed scip-dotnet 0.2.16")
}

// Without Homebrew a toolchain is not installed: its official page is printed.
func TestSetupToolchainWithoutBrewPrintsURL(t *testing.T) {
	h := newSetupHarness(t, true)
	out := h.run(csharpRepo(t), "y\n", false, false)
	mustContain(t, out, "https://dotnet.microsoft.com/download", "To install it yourself")
	if len(h.runner.ran) != 0 {
		t.Fatalf("ran %v without Homebrew", h.runner.ran)
	}
}

// Without a terminal: the plan is printed and nothing is installed.
func TestSetupNonInteractivePlanOnly(t *testing.T) {
	h := newSetupHarness(t, false, "brew", "cmake")
	for _, dir := range []string{pythonRepo(t), csharpRepo(t), cmakeRepo(t)} {
		out := h.run(dir, "", false, false)
		mustContain(t, out, "plan only", "Nothing is installed")
	}
	if len(h.provision) != 0 || len(h.runner.ran) != 0 {
		t.Fatalf("non-interactive setup acted: provisioned %v, ran %v", h.provision, h.runner.ran)
	}
	if _, err := os.Stat(h.cfgPath); err == nil {
		t.Fatal("a non-interactive run remembered an answer nobody gave")
	}
}

// --yes accepts the default-yes offers only: the pinned indexer, never a
// toolchain and never a repository build.
func TestSetupYesScope(t *testing.T) {
	h := newSetupHarness(t, false, "brew", "cmake")
	h.run(pythonRepo(t), "", true, false)
	if len(h.provision) != 1 {
		t.Fatalf("--yes did not install the pinned indexer: %v", h.provision)
	}
	out := h.run(csharpRepo(t), "", true, false)
	mustContain(t, out, "a toolchain is installed only after a yes at a terminal")
	out = h.run(cmakeRepo(t), "", true, false)
	mustContain(t, out, "--allow-repo-build")
	if len(h.runner.ran) != 0 {
		t.Fatalf("--yes ran %v", h.runner.ran)
	}
}

// When interactive=true and yes=true, --yes takes effect without asking or reading stdin.
func TestSetupInteractiveWithYesFlagDoesNotPrompt(t *testing.T) {
	h := newSetupHarness(t, true)
	// Empty input string: if it prompted, it would read EOF and fail/not install.
	out := h.run(pythonRepo(t), "", true, false)
	mustContain(t, out, "Installed scip-python")
	if len(h.provision) != 1 || h.provision[0] != "scip-python" {
		t.Fatalf("provisioned %v, want scip-python", h.provision)
	}
}

// A repository build runs only on an explicit yes or --allow-repo-build, and
// --allow-repo-build never installs the helpers it needs.
func TestSetupRepoBuildGate(t *testing.T) {
	h := newSetupHarness(t, true, "cmake")
	dir := cmakeRepo(t)
	out := h.run(dir, "\n", false, false)
	mustContain(t, out, "runs the repository's own build scripts", "[y/N]")
	if len(h.runner.ran) != 0 {
		t.Fatalf("default no ran %v", h.runner.ran)
	}

	h2 := newSetupHarness(t, false, "cmake")
	dir2 := cmakeRepo(t)
	h2.run(dir2, "", false, true)
	if len(h2.runner.ran) != 1 || !strings.Contains(h2.runner.ran[0], "-DCMAKE_EXPORT_COMPILE_COMMANDS=ON") {
		t.Fatalf("--allow-repo-build ran %v", h2.runner.ran)
	}
	if _, err := os.Stat(filepath.Join(dir2, "compile_commands.json")); err != nil {
		t.Fatalf("compile_commands.json not copied beside the project: %v", err)
	}

	h3 := newSetupHarness(t, false, "brew")
	out = h3.run(cmakeRepo(t), "", false, true)
	mustContain(t, out, "never installed without a yes")
	if len(h3.runner.ran) != 0 {
		t.Fatalf("--allow-repo-build installed a helper: %v", h3.runner.ran)
	}
}

// A failed install is reported and setup goes on; it never returns an error.
func TestSetupFailureContinues(t *testing.T) {
	h := newSetupHarness(t, true, "brew")
	h.runner.fail["brew"] = true
	out := h.run(csharpRepo(t), "y\n", false, false)
	mustContain(t, out, "Failed:", "graded edges only", "stays graded")
}

// The closing line names the languages that stay graded.
func TestSetupClosingLine(t *testing.T) {
	h := newSetupHarness(t, true)
	out := h.run(csharpRepo(t), "\n", false, false)
	mustContain(t, out, "C# stays graded, not proven", "graphlume indexers list shows this again")
}

func runIndexersList(t *testing.T, dir string) string {
	t.Helper()
	cfg := config.Defaults()
	cfg.RepoRoot = dir
	cmd := newIndexersListCmd(&Global{cfg: cfg})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(nil)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// A C++ tree built with SCons, a Visual Studio solution and a few Python
// scripts with no project file: the shape of a game engine repository.
func TestIndexersListRowsForUnplannedLanguages(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"neo/SConstruct": "", "neo/doom.sln": "", "neo/game/Game.cpp": "", "neo/game/Game.h": "",
		"tools/a.py": "", "tools/b.py": "",
	})
	out := runIndexersList(t, dir)
	mustContain(t, out,
		"cpp", "scip-clang", "blocked: 2 files, no compile_commands.json", "neo",
		"python", "not planned: 2 files, no project",
		"needs compile_commands.json from a working build", "--allow-repo-build", "SCons", "bear -- scons")
	if strings.Contains(out, "Toolchain:") {
		t.Errorf("printed an empty Toolchain line:\n%s", out)
	}
	if strings.Contains(out, "csharp") {
		t.Errorf("a C++ solution file was planned as C#:\n%s", out)
	}
}

// scip-dotnet's row says the .NET SDK comes first.
func TestIndexersListDotnetNeedsSDK(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	out := runIndexersList(t, csharpRepo(t))
	mustContain(t, out, "blocked: needs dotnet", ".NET SDK first", "dotnet tool install --global scip-dotnet")
}

// A CMake project gets the configure command in the C/C++ note.
func TestIndexersListCMakeNote(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	out := runIndexersList(t, cmakeRepo(t))
	mustContain(t, out, "CMake", "-DCMAKE_EXPORT_COMPILE_COMMANDS=ON")
}

// failingReader fails the test on any read: nothing may be asked.
type failingReader struct{ t *testing.T }

func (r failingReader) Read([]byte) (int, error) {
	r.t.Error("setup read stdin under --json")
	return 0, io.EOF
}

// H4: under --json the guided setup asks nothing, even at a terminal: its
// output is discarded, so a question would be invisible and the read would
// hang. --yes still accepts the default-yes offers.
func TestSetupUnderJSONNeverPrompts(t *testing.T) {
	h := newSetupHarness(t, true, "brew", "cmake")
	for _, dir := range []string{pythonRepo(t), csharpRepo(t), cmakeRepo(t)} {
		cfg, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		g := &Global{cfg: cfg, JSON: true}
		runGuidedSetup(context.Background(), g, failingReader{t}, io.Discard, true, false)
	}
	if len(h.provision) != 1 || h.provision[0] != "scip-python" {
		t.Fatalf("provisioned %v, want scip-python", h.provision)
	}
	if len(h.runner.ran) != 0 {
		t.Fatalf("ran %v", h.runner.ran)
	}
}

func noNodeSetupRepo(t *testing.T) string {
	t.Helper()
	if !indexer.ManagedNodeAvailable() {
		t.Skip("no managed Node for this platform")
	}
	// No node on PATH, and the toolchains in a directory of their own.
	t.Setenv("PATH", t.TempDir())
	t.Setenv(indexer.ToolchainDirEnv, t.TempDir())
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"package.json": `{"name":"x"}`, "tsconfig.json": "{}", "a.ts": "export const a = 1\n"})
	return dir
}

// H5: provision: never covers the managed Node too: setup neither offers
// nor downloads it, and the config is not touched.
func TestSetupManagedNodeHonoursProvisionNever(t *testing.T) {
	h := newSetupHarness(t, false)
	dir := noNodeSetupRepo(t)
	if err := os.WriteFile(h.cfgPath, []byte("accuracy:\n  indexers:\n    provision: never\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := h.run(dir, "", true, false)
	if strings.Contains(out, "Let GraphLume download its own Node.js") || strings.Contains(out, "Downloading Node.js") {
		t.Fatalf("managed Node offered under provision: never:\n%s", out)
	}
	if b, _ := os.ReadFile(h.cfgPath); strings.Contains(string(b), "managed_node") {
		t.Fatalf("config mutated:\n%s", b)
	}
}

// H5: managed_node is recorded only after the Node is installed. Here the
// download is refused by the test network guard, so nothing is recorded.
func TestSetupManagedNodeRecordsConfigOnlyAfterInstall(t *testing.T) {
	h := newSetupHarness(t, false)
	dir := noNodeSetupRepo(t)
	t.Setenv(download.OfflineEnv, "")
	t.Setenv(download.TestNetworkEnv, "")
	out := h.run(dir, "", true, false)
	if !strings.Contains(strings.ToLower(out), "failed") {
		t.Fatalf("the managed Node download was not attempted:\n%s", out)
	}
	if b, _ := os.ReadFile(h.cfgPath); strings.Contains(string(b), "managed_node") {
		t.Fatalf("managed_node recorded though no Node was installed:\n%s", b)
	}
}

// A yes typed at a re-offer forgets the earlier no only once the install
// succeeds: when it fails, the user config is exactly as it was.
func TestSetupDeclinedOfferFailedInstallKeepsTheNo(t *testing.T) {
	h := newSetupHarness(t, true)
	dir := pythonRepo(t)
	if err := os.WriteFile(h.cfgPath, []byte("accuracy:\n  indexers:\n    declined:\n      - indexer:scip-python\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(h.cfgPath) //nolint:gosec // test temp path
	setupProvision = func(_ context.Context, _ indexer.Plan, ins []indexer.Install, _ indexer.Options) ([]indexer.Installed, []indexer.ProvisionFailure) {
		var failed []indexer.ProvisionFailure
		for _, in := range ins {
			failed = append(failed, indexer.ProvisionFailure{Install: in, Err: errors.New("download refused")})
		}
		return nil, failed
	}
	out := h.run(dir, "y\ny\ny\n", false, false)
	mustContain(t, out, "You declined this before", "download refused")
	after, _ := os.ReadFile(h.cfgPath) //nolint:gosec // test temp path
	if !bytes.Equal(before, after) {
		t.Fatalf("a failed install changed the user config:\nbefore:\n%s\nafter:\n%s\n%s", before, after, out)
	}
}

// The answer to the Java offer (run it in a container when Docker answers, or
// run the repository's build with the JDK found here) is recorded in the user
// config only once scip-java is installed: a failed install leaves the config
// byte-identical.
func TestSetupJavaFailedInstallLeavesConfigAlone(t *testing.T) {
	h := newSetupHarness(t, true)
	bin := os.Getenv("PATH")
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho 27.0.0\n"), 0o700); err != nil { //nolint:gosec // test stand-in executable
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"pom.xml": "<project/>\n", "src/main/java/A.java": "class A {}\n"})
	if err := os.WriteFile(h.cfgPath, []byte("# mine\naccuracy:\n  mode: auto\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(h.cfgPath) //nolint:gosec // test temp path
	setupProvision = func(_ context.Context, _ indexer.Plan, ins []indexer.Install, _ indexer.Options) ([]indexer.Installed, []indexer.ProvisionFailure) {
		var failed []indexer.ProvisionFailure
		for _, in := range ins {
			h.provision = append(h.provision, string(in.Indexer))
			failed = append(failed, indexer.ProvisionFailure{Install: in, Err: errors.New("pull refused")})
		}
		return nil, failed
	}
	out := h.run(dir, strings.Repeat("y\n", 8), false, false)
	if len(h.provision) == 0 {
		t.Fatalf("the container offer was not taken:\n%s", out)
	}
	mustContain(t, out, "pull refused")
	after, _ := os.ReadFile(h.cfgPath) //nolint:gosec // test temp path
	if !bytes.Equal(before, after) {
		t.Fatalf("a failed container install changed the user config:\nbefore:\n%s\nafter:\n%s\n%s", before, after, out)
	}
}

// Java that already runs in a container is still asked for the yes to the
// repository's build: the question says the build runs in a container,
// defaults to no, and only its yes is recorded as build consent.
func TestSetupJavaInAContainerAsksForTheBuild(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		consent     bool
	}{
		{"no", "n\n", false},
		{"left at its default", "\n", false},
		{"yes", "y\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newSetupHarness(t, true)
			bin := os.Getenv("PATH")
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho 27.0.0\n"), 0o700); err != nil { //nolint:gosec // test stand-in executable
				t.Fatal(err)
			}
			if err := os.WriteFile(h.cfgPath, []byte("accuracy:\n  indexers:\n    containers: [java]\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{"pom.xml": "<project/>\n", "src/main/java/A.java": "class A {}\n"})
			out := h.run(dir, tc.input, false, false)
			mustContain(t, out, "Maven build with scip-java, in a container?", "java_network")
			cfgText, _ := os.ReadFile(h.cfgPath) //nolint:gosec // test temp path
			if got := strings.Contains(string(cfgText), "repo_builds:"); got != tc.consent {
				t.Fatalf("build consent recorded = %v, want %v:\n%s\n%s", got, tc.consent, cfgText, out)
			}
		})
	}
}

// Taking the Java container offer is not the yes to the build: that question
// follows it in the same run, and is not asked when the offer is declined.
// The two offers are the ones a machine with Docker and no JDK gets.
func TestSetupJavaContainerOfferIsFollowedByTheBuildQuestion(t *testing.T) {
	for _, tc := range []struct {
		name, input          string
		asked, container, ok bool
	}{
		{"container yes, build no", "y\nn\n", true, true, false},
		{"container yes, build yes", "y\ny\n", true, true, true},
		{"container no", "n\ny\n", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newSetupHarness(t, true)
			root := t.TempDir()
			plan := indexer.Plan{
				RepoRoot:  root,
				Runner:    indexer.RunnerNative,
				Toolchain: indexer.Toolchain{Tools: map[indexer.Tool]indexer.ToolStatus{indexer.ToolDocker: {Tool: indexer.ToolDocker, Present: true}}},
				Steps: []indexer.Step{{
					Project:      indexer.Project{Language: indexer.LangJava, Dir: ".", Markers: []string{"pom.xml"}},
					MissingTools: []indexer.Tool{indexer.ToolJava, indexer.ToolMaven},
					Blocked:      true,
					Reason:       "java, mvn are not installed",
				}},
			}
			items := indexer.SetupItems(plan, indexer.SetupEnv{GOOS: "darwin", LookPath: h.runner.LookPath})
			if len(items) != 2 {
				t.Fatalf("items = %+v, want the container offer and the build question", items)
			}
			cfg := config.Config{RepoRoot: root}
			var out bytes.Buffer
			s := &guidedSetup{ctx: context.Background(), g: &Global{cfg: cfg}, cfg: cfg, out: &out,
				in: bufio.NewReader(strings.NewReader(tc.input)), interactive: true, run: h.runner, configPath: h.cfgPath,
				declined: map[string]bool{}, again: map[string]bool{}, present: map[string]bool{}}
			s.walk(items)
			if got := strings.Contains(out.String(), "Maven build with scip-java, in a container?"); got != tc.asked {
				t.Fatalf("build question asked = %v, want %v:\n%s", got, tc.asked, out.String())
			}
			cfgText, _ := os.ReadFile(h.cfgPath) //nolint:gosec // test temp path
			if got := strings.Contains(string(cfgText), "containers:"); got != tc.container {
				t.Fatalf("container recorded = %v, want %v:\n%s\n%s", got, tc.container, cfgText, out.String())
			}
			if got := strings.Contains(string(cfgText), "repo_builds:"); got != tc.ok {
				t.Fatalf("build consent recorded = %v, want %v:\n%s\n%s", got, tc.ok, cfgText, out.String())
			}
		})
	}
}
