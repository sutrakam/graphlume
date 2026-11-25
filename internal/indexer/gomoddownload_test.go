package indexer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func goModAt(t *testing.T, root, dir, goLine string) {
	t.Helper()
	p := filepath.Join(root, dir)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "module example.com/" + filepath.Base(dir) + "\n\n" + goLine + "\n\nrequire example.com/x v1.0.0\n"
	if err := os.WriteFile(filepath.Join(p, "go.mod"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func goToolchain(version string) Toolchain {
	return Toolchain{Tools: map[Tool]ToolStatus{ToolGo: {Tool: ToolGo, Present: true, Version: "go version " + version + " darwin/arm64"}}}
}

// TestGoModDownloadNeverOffersWhatCannotRun: six modules asking for go 1.26.5
// on a machine with go1.23.2 were offered `go mod download`, run with
// GOTOOLCHAIN=local, and all six failed after a yes. Those modules now get an
// offer that names the Go it downloads and runs with it; modules the installed
// Go can read keep the plain offer.
func TestGoModDownloadNeverOffersWhatCannotRun(t *testing.T) {
	root := t.TempDir()
	goModAt(t, root, "svc/a", "go 1.26.5")
	goModAt(t, root, "svc/b", "go 1.26")
	goModAt(t, root, "svc/old", "go 1.21")

	items := goModDownloadItems(root, []string{"svc/a", "svc/b", "svc/old"}, goToolchain("go1.23.2"), "")
	if len(items) != 2 {
		t.Fatalf("got %d offers, want a plain one and one that downloads Go: %+v", len(items), items)
	}
	plain, newer := items[0], items[1]
	if len(plain.Dirs) != 1 || !strings.HasSuffix(plain.Dirs[0], "old") || len(plain.Env) != 0 {
		t.Errorf("plain offer = dirs %v env %v, want svc/old with no environment", plain.Dirs, plain.Env)
	}
	if len(newer.Dirs) != 2 {
		t.Errorf("download offer covers %v, want svc/a and svc/b", newer.Dirs)
	}
	if len(newer.Env) != 1 || newer.Env[0] != "GOTOOLCHAIN=go1.26.5" {
		t.Errorf("download offer env = %v, want GOTOOLCHAIN=go1.26.5 (the newest any module asks for)", newer.Env)
	}
	for _, want := range []string{"1.26.5", "about 70 MB"} {
		if !strings.Contains(newer.Question+newer.Download, want) {
			t.Errorf("the offer does not name %q: %q / %q", want, newer.Question, newer.Download)
		}
	}
	if !strings.Contains(newer.Missing, "go1.23.2") {
		t.Errorf("Missing %q does not name the installed Go", newer.Missing)
	}
}

// TestGoModDownloadRespectsGOTOOLCHAINLocal: a user who set GOTOOLCHAIN=local
// refused toolchain downloads; they are told what to install, not asked.
func TestGoModDownloadRespectsGOTOOLCHAINLocal(t *testing.T) {
	root := t.TempDir()
	goModAt(t, root, "svc/a", "go 1.26.5")
	items := goModDownloadItems(root, []string{"svc/a"}, goToolchain("go1.23.2"), "local")
	if len(items) != 1 || items[0].Question != "" || len(items[0].Env) != 0 {
		t.Fatalf("want one advice-only offer, got %+v", items)
	}
	if !strings.Contains(strings.Join(items[0].Notes, " "), "Install it") {
		t.Errorf("notes do not say what to do: %v", items[0].Notes)
	}
}

// TestGoModDownloadPlainWhenTheInstalledGoReadsEverything: nothing changes for
// the common case.
func TestGoModDownloadPlainWhenTheInstalledGoReadsEverything(t *testing.T) {
	root := t.TempDir()
	goModAt(t, root, "a", "go 1.22")
	items := goModDownloadItems(root, []string{"a"}, goToolchain("go1.26.5"), "")
	if len(items) != 1 || len(items[0].Env) != 0 || items[0].Key != "fetch:go-mod-download:a" {
		t.Fatalf("want the plain offer, got %+v", items)
	}
}

// TestOnlyNamedLanguagesRunInAContainer: accuracy.indexers.containers moves
// Java into a container and leaves Python and TypeScript native, which the
// global runner could not do.
func TestOnlyNamedLanguagesRunInAContainer(t *testing.T) {
	plan := Plan{Runner: RunnerNative, Containers: containerLanguages([]string{"Java "})}
	if got := plan.RunnerFor(LangJava); got != RunnerDocker {
		t.Errorf("java runs %s", got)
	}
	for _, l := range []Language{LangPython, LangTypeScript, LangGo} {
		if got := plan.RunnerFor(l); got != RunnerNative {
			t.Errorf("%s runs %s, want native", l, got)
		}
	}
	e := &Executor{RunnerKind: RunnerNative, Containers: plan.Containers}
	p := &Provisioner{RunnerKind: RunnerNative, Containers: plan.Containers}
	if e.kindFor(LangJava) != RunnerDocker || p.kindFor(LangJava) != RunnerDocker || e.kindFor(LangPython) != RunnerNative {
		t.Error("the executor or provisioner disagrees with the plan")
	}
	if got := (Plan{Runner: RunnerDocker}).RunnerFor(LangPython); got != RunnerDocker {
		t.Errorf("runner: docker no longer applies to every language: %s", got)
	}
	tools := toolsFor([]Project{{Language: LangJava}, {Language: LangPython}}, plan.RunnerFor)
	if !slices.Contains(tools, ToolDocker) || !slices.Contains(tools, ToolNode) {
		t.Errorf("tools probed = %v, want docker for Java and node for Python", tools)
	}
}
