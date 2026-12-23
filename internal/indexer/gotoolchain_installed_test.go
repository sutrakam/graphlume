package indexer

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The tests below pin the toolchain a scip-go run uses relative to the Go the
// user has installed. Running with GraphLume's own release made every machine
// with an older Go download a whole toolchain that nobody had been told about.

func TestGoRunToolchainUsesTheInstalledGo(t *testing.T) {
	t.Parallel()
	installed := goVersion{1, 24, 2}
	for _, tc := range []struct{ mod, want string }{
		{"module x\n\ngo 1.21\n", "local"},
		{"module x\n\ngo 1.24.2\n", "local"},
		{"module x\n\ngo 1.25.3\n", "go1.25.3"},
		{"module x\n\ngo 1.21\n\ntoolchain go1.99.9\n", "local"}, // the toolchain line is never obeyed
		{"module x\ngo $(whoami)\n", "local"},
		{"", "local"},
	} {
		dir := writeRepo(t, map[string]string{"go.mod": tc.mod})
		if got := goRunToolchain(dir, installed); got != tc.want {
			t.Errorf("go.mod %q with Go 1.24.2 installed: GOTOOLCHAIN=%q, want %q", tc.mod, got, tc.want)
		}
	}
}

func TestInstalledGoReadsTheVersionBanner(t *testing.T) {
	t.Parallel()
	tc := Toolchain{Tools: map[Tool]ToolStatus{ToolGo: {Tool: ToolGo, Present: true, Version: "go version go1.24.2 darwin/arm64"}}}
	if v, ok := installedGo(tc); !ok || v.String() != "go1.24.2" {
		t.Errorf("installedGo = %v, %v; want go1.24.2", v, ok)
	}
	if _, ok := installedGo(Toolchain{}); ok {
		t.Error("no Go on PATH must read as unknown")
	}
}

func TestExecutorRunsScipGoWithTheInstalledGo(t *testing.T) {
	t.Parallel()
	root := writeRepo(t, map[string]string{"old/go.mod": "module old\n\ngo 1.21\n"})
	e := &Executor{InstalledGo: "go1.24.2"}
	if v := e.goToolchain(filepath.Join(root, "old")); v != "local" {
		t.Errorf("an old module runs with %q, want the installed Go (local)", v)
	}
}

// TestGoProbeAsksAboutTheInstalledGo: run inside a project whose go.mod wants
// a newer Go, `go version` switched toolchains and failed, so the installed
// release read as unknown and the download that followed went unannounced.
func TestGoProbeAsksAboutTheInstalledGo(t *testing.T) {
	t.Parallel()
	r := newFakeRunner("go")
	var seen Command
	r.handle("go", func(c Command) (Result, error) {
		seen = c
		return Result{Stdout: []byte("go version go1.24.2 darwin/arm64\n")}, nil
	})
	st := probeOne(context.Background(), r, nil, ToolGo)
	if st.Version == "" || !strings.Contains(st.Version, "go1.24.2") {
		t.Fatalf("version = %q", st.Version)
	}
	if !containsEnv(seen.Env, "GOTOOLCHAIN=local") {
		t.Errorf("go version ran without GOTOOLCHAIN=local: %v", seen.Env)
	}
	if seen.Dir == "" {
		t.Error("go version ran in the project directory, where its go.mod can switch the toolchain")
	}
}

func containsEnv(env []string, kv string) bool {
	for _, e := range env {
		if e == kv {
			return true
		}
	}
	return false
}

// TestToolchainNamesAPatchRelease: GOTOOLCHAIN=go1.99 failed with "go1.99 is a
// language version but not a toolchain version"; from Go 1.21 the toolchain for
// a directive without a patch is the first release, go1.X.0.
func TestToolchainNamesAPatchRelease(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		v    goVersion
		want string
	}{
		{goVersion{1, 99, 0}, "go1.99.0"},
		{goVersion{1, 26, 0}, "go1.26.0"},
		{goVersion{1, 25, 3}, "go1.25.3"},
		{goVersion{1, 20, 0}, "go1.20"}, // before 1.21 the first release had no .0
	} {
		if got := tc.v.toolchain(); got != tc.want {
			t.Errorf("%v.toolchain() = %q, want %q", tc.v, got, tc.want)
		}
	}
	dir := writeRepo(t, map[string]string{"go.mod": "module x\n\ngo 1.99\n"})
	if got := goRunToolchain(dir, goVersion{1, 24, 2}); got != "go1.99.0" {
		t.Errorf("goRunToolchain for `go 1.99` = %q, want go1.99.0", got)
	}
}

// TestUserCanRefuseAGoDownload: GOTOOLCHAIN=local in the environment keeps
// scip-go on the installed Go, whatever the module asks for.
func TestUserCanRefuseAGoDownload(t *testing.T) {
	dir := writeRepo(t, map[string]string{"go.mod": "module x\n\ngo 1.99\n"})
	e := &Executor{InstalledGo: "go1.24.2"}
	t.Setenv("GOTOOLCHAIN", "local")
	if v := e.goToolchain(dir); v != "local" {
		t.Errorf("with GOTOOLCHAIN=local set, scip-go runs with %q", v)
	}
}

// TestAGoDownloadIsNamedFirst: `graphlume indexers install` ran scip-go on a
// module asking for a newer Go, and the go command downloaded it unannounced.
func TestAGoDownloadIsNamedFirst(t *testing.T) {
	dir := writeRepo(t, map[string]string{"go.mod": "module x\n\ngo 1.99\n"})
	t.Setenv("GOTOOLCHAIN", "")
	var buf bytes.Buffer
	e := &Executor{InstalledGo: "go1.24.2", Log: slog.New(slog.NewTextHandler(&buf, nil))}
	if v := e.goToolchain(dir); v != "go1.99.0" {
		t.Fatalf("toolchain = %q", v)
	}
	for _, want := range []string{"downloads go1.99.0", "go1.24.2", "GOTOOLCHAIN=local"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the notice lacks %q: %s", want, buf.String())
		}
	}
	buf.Reset()
	old := writeRepo(t, map[string]string{"go.mod": "module y\n\ngo 1.21\n"})
	if v := e.goToolchain(old); v != "local" || buf.Len() != 0 {
		t.Errorf("a module the installed Go covers ran with %q and printed %q", v, buf.String())
	}
}

// TestInstallingScipGoNamesItsGoDownload: `go install` of the pinned scip-go
// uses the Go GraphLume was built with, and an older installed Go fetched that
// release with no notice in `indexers install --yes`.
func TestInstallingScipGoNamesItsGoDownload(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "")
	self, ok := parseGoVersion(runtime.Version())
	if !ok {
		t.Skipf("non-release toolchain %s", runtime.Version())
	}
	var buf bytes.Buffer
	p := &Provisioner{InstalledGo: "go1.1.0", Log: slog.New(slog.NewTextHandler(&buf, nil))}
	if got := p.goInstallToolchain(Pin{Indexer: SCIPGo}); got != "GOTOOLCHAIN="+self.toolchain() {
		t.Errorf("toolchain entry = %q", got)
	}
	if !strings.Contains(buf.String(), "downloads "+self.toolchain()) || !strings.Contains(buf.String(), "GOTOOLCHAIN=local") {
		t.Errorf("no notice before the download: %q", buf.String())
	}
	buf.Reset()
	p.InstalledGo = self.String()
	p.goInstallToolchain(Pin{Indexer: SCIPGo})
	if buf.Len() != 0 {
		t.Errorf("a notice with the same Go installed: %q", buf.String())
	}
	t.Setenv("GOTOOLCHAIN", "local")
	if got := p.goInstallToolchain(Pin{Indexer: SCIPGo}); got != "GOTOOLCHAIN=local" {
		t.Errorf("GOTOOLCHAIN=local was overridden: %q", got)
	}
}

// TestCargoProbeNeverInstallsAToolchain: cargo is usually a rustup proxy, and
// run inside a project with a rust-toolchain file it installs the toolchain
// that file names before answering --version.
func TestCargoProbeNeverInstallsAToolchain(t *testing.T) {
	t.Parallel()
	r := newFakeRunner("cargo")
	var seen Command
	r.handle("cargo", func(c Command) (Result, error) {
		seen = c
		return Result{Stdout: []byte("cargo 1.80.0\n")}, nil
	})
	st := probeOne(context.Background(), r, nil, ToolCargo)
	if !strings.Contains(st.Version, "1.80.0") {
		t.Fatalf("version = %q", st.Version)
	}
	if !containsEnv(seen.Env, "RUSTUP_AUTO_INSTALL=0") {
		t.Errorf("cargo --version ran without RUSTUP_AUTO_INSTALL=0: %v", seen.Env)
	}
	if seen.Dir == "" {
		t.Error("cargo --version ran in the project directory, where a rust-toolchain file picks the toolchain")
	}
}

// scip-go --version runs `go list -m` in its working directory: inside a
// project whose go.mod wants a newer Go it tried to download that toolchain
// and stalled resolve for the 10 s probe timeout. Every probe, of a tool or
// of an installed indexer, runs outside the project with toolchain switching
// and module fetches off.
func TestEveryProbeIsLocalAndOffline(t *testing.T) {
	t.Parallel()
	check := func(what string, seen Command) {
		t.Helper()
		for _, kv := range []string{"GOTOOLCHAIN=local", "GOPROXY=off", "RUSTUP_AUTO_INSTALL=0"} {
			if !containsEnv(seen.Env, kv) {
				t.Errorf("%s probe ran without %s", what, kv)
			}
		}
		if seen.Dir == "" {
			t.Errorf("%s probe ran in the project directory", what)
		}
	}
	for _, tool := range []Tool{ToolGo, ToolCargo, ToolNode} {
		r := newFakeRunner(string(tool))
		var seen Command
		r.handle(string(tool), func(c Command) (Result, error) {
			seen = c
			return Result{Stdout: []byte("1.0.0\n")}, nil
		})
		_ = probeOne(context.Background(), r, nil, tool)
		check(string(tool), seen)
	}

	r := newFakeRunner("scip-go")
	var seen Command
	r.handle("scip-go", func(c Command) (Result, error) {
		seen = c
		return Result{Stdout: []byte("0.2.7\n")}, nil
	})
	p := &Provisioner{Runner: r}
	if _, ok := p.Available(context.Background(), Pin{Indexer: SCIPGo, Binary: "scip-go", VersionArgs: []string{"--version"}}); !ok {
		t.Fatal("scip-go on PATH was not available")
	}
	check("scip-go", seen)
}
