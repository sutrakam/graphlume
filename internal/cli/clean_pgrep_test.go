package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/procreg"
)

// TestStopProcessesLooksOnlyAtThisUsersGraphLume: clean --everything and
// uninstall stop GraphLume processes of the user running them, never another
// user's (which, run with sudo, the signal would reach).
func TestStopProcessesLooksOnlyAtThisUsersGraphLume(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("no pgrep on Windows")
	}
	args := pgrepGraphlumeArgs()
	i := slices.Index(args, "-u")
	if i < 0 || i+1 >= len(args) || args[i+1] != strconv.Itoa(os.Getuid()) {
		t.Errorf("pgrep %v is not limited to uid %d", args, os.Getuid())
	}
	if !slices.Contains(args, "-x") || args[len(args)-1] != "graphlume" {
		t.Errorf("pgrep %v does not match the exact name graphlume", args)
	}
}

// TestCleanProcessesWithoutPgrepUsesRegistry: on Windows, or where pgrep is
// missing, clean --processes printed "No running GraphLume processes found"
// without having looked, and --all then removed ~/.graphlume under running
// processes. It now stops the registered processes and says the search was
// limited instead of claiming none run.
func TestCleanProcessesWithoutPgrepUsesRegistry(t *testing.T) {
	wasPgrep, wasList := pgrepUsable, projectProcesses
	t.Cleanup(func() { pgrepUsable, projectProcesses = wasPgrep, wasList })
	pgrepUsable = func() bool { return false }

	projectProcesses = func() ([]procreg.Entry, error) {
		return []procreg.Entry{{PID: 424242, Command: "serve"}, {PID: os.Getpid(), Command: "ui"}}, nil
	}
	pids, registryOnly, err := killGraphlumeProcesses(true)
	if err != nil || !registryOnly || !slices.Equal(pids, []int{424242}) {
		t.Fatalf("killGraphlumeProcesses = %v, %v, %v; want [424242] from the registry", pids, registryOnly, err)
	}

	projectProcesses = func() ([]procreg.Entry, error) { return nil, nil }
	t.Setenv("HOME", t.TempDir())
	g := &Global{cfg: config.Config{RepoRoot: t.TempDir()}}
	cmd := newCleanCmd(g)
	cmd.SetArgs([]string{"--processes", "--dry-run"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "No running GraphLume processes found") {
		t.Errorf("claimed none found without pgrep:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Only registered GraphLume processes") {
		t.Errorf("no warning that discovery was limited:\n%s", out.String())
	}
}

// clean --self removes the gl link beside the binary with it, so no dangling
// gl is left on PATH; a gl that is not a link to this binary stays.
func TestCleanSelfRemovesGLLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	for _, foreign := range []bool{false, true} {
		dir := t.TempDir()
		exe := filepath.Join(dir, "graphlume")
		if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		gl := filepath.Join(dir, "gl")
		if foreign {
			if err := os.WriteFile(gl, []byte("#!/bin/sh\necho other\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Symlink("graphlume", gl); err != nil {
			t.Fatal(err)
		}
		old := selfExecutable
		selfExecutable = func() (string, error) { return exe, nil }
		_, _, err := cleanBinarySelf(false)
		selfExecutable = old
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(exe); !os.IsNotExist(err) {
			t.Errorf("binary still there: %v", err)
		}
		_, err = os.Lstat(gl)
		if foreign && err != nil {
			t.Errorf("a gl that is not ours was removed: %v", err)
		}
		if !foreign && !os.IsNotExist(err) {
			t.Errorf("gl link left behind: %v", err)
		}
	}
}

// TestStandInProcess is not a test: started by the one below, it stays alive
// until it is killed.
func TestStandInProcess(t *testing.T) {
	if os.Getenv("GRAPHLUME_TEST_STAND_IN") == "" {
		t.Skip("only runs as another test's process")
	}
	time.Sleep(30 * time.Second)
}

// A GraphLume process started as gl is stopped by clean; a program of some
// other file that happens to be named gl is not.
func TestShortNameProcessIsOursOnlyWhenSameFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no ps or /proc on Windows")
	}
	// This test binary is the stand-in: a system tool can be one program that
	// goes by the name it is started as (sleep on current Ubuntu) and exits
	// when that name is gl.
	real, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if real, err = filepath.EvalSymlinks(real); err != nil {
		t.Fatal(err)
	}
	gl := filepath.Join(t.TempDir(), "gl")
	if err := os.Symlink(real, gl); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(gl, "-test.run=^TestStandInProcess$") //nolint:gosec // a stand-in process named gl
	cmd.Env = append(os.Environ(), "GRAPHLUME_TEST_STAND_IN=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	time.Sleep(200 * time.Millisecond)
	if !isOurShortNameProcess(cmd.Process.Pid, real) {
		t.Errorf("gl running %s not recognised as ours", real)
	}
	other := filepath.Join(t.TempDir(), "graphlume")
	if err := os.WriteFile(other, []byte("x"), 0o755); err != nil { //nolint:gosec // stand-in
		t.Fatal(err)
	}
	if isOurShortNameProcess(cmd.Process.Pid, other) {
		t.Error("a gl of another file taken for ours")
	}
	if args := pgrepShortNameArgs(); args[len(args)-1] != "gl" || !slices.Contains(args, "-x") || !slices.Contains(args, strconv.Itoa(os.Getuid())) {
		t.Errorf("pgrep %v does not match exactly gl for this user", args)
	}
}

// --self --dry-run names the gl link it would remove and removes nothing.
func TestCleanSelfDryRunListsGLLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "graphlume")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // stand-in
		t.Fatal(err)
	}
	gl := filepath.Join(dir, "gl")
	if err := os.Symlink("graphlume", gl); err != nil {
		t.Fatal(err)
	}
	old := selfExecutable
	selfExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { selfExecutable = old })
	_, extra, err := cleanBinarySelf(true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(extra, []string{gl}) {
		t.Errorf("dry run lists %v, want [%s]", extra, gl)
	}
	if _, err := os.Lstat(gl); err != nil {
		t.Errorf("dry run removed gl: %v", err)
	}
}
