package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// markerScript writes an executable script that, if run, creates marker.
func markerScript(t *testing.T, path, marker string) {
	t.Helper()
	body := "#!/bin/sh\ntouch '" + marker + "'\necho 'graphlume v0.0.1'\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil { //nolint:gosec // G306: the test needs an executable script
		t.Fatal(err)
	}
}

// runHookHealth runs every hook-health path a user can reach: the status
// report, the hooks status command and the doctor check.
func runHookHealth(t *testing.T, root string) HooksReport {
	t.Helper()
	rep := AllHooksStatus(root)
	g := &Global{cfg: config.Config{RepoRoot: root}}
	var out bytes.Buffer
	cmd := newHooksStatusCmd(g)
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	_ = gitHooksDoctorChecks(root)
	return rep
}

func assertNotRun(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("hook-health check executed the hook's binary (marker %s exists)", marker)
	}
}

func TestHookHealthNeverExecutesForeignBinary(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("marker script needs a POSIX shell")
	}
	root := newRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	evil := filepath.Join(root, "evil")
	markerScript(t, evil, marker)
	if _, err := InstallCommitHook(root, "./evil"); err != nil {
		t.Fatal(err)
	}
	rep := runHookHealth(t, root)
	assertNotRun(t, marker)
	if rep.PostCommit.BinaryMissing {
		t.Fatalf("BinaryMissing = true for %s, which exists in the repo", evil)
	}
	if !sameExecutable(rep.PostCommit.OtherBinary, evil) {
		t.Fatalf("OtherBinary = %q, want %q", rep.PostCommit.OtherBinary, evil)
	}
	if rep.PostCommit.Healthy() {
		t.Fatal("Healthy() = true for a hook that runs a different binary")
	}
	checks := gitHooksDoctorChecks(root)
	if len(checks) == 0 || checks[0].Status != "warn" || !strings.Contains(checks[0].Detail, "hook runs a different binary: ") {
		t.Fatalf("doctor checks = %+v, want warn naming the different binary", checks)
	}
	assertNotRun(t, marker)
}

func TestHookHealthAbsoluteForeignPathNotRun(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("marker script needs a POSIX shell")
	}
	root := newRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	other := filepath.Join(t.TempDir(), "graphlume")
	markerScript(t, other, marker)
	if _, err := InstallCommitHook(root, other); err != nil {
		t.Fatal(err)
	}
	rep := runHookHealth(t, root)
	assertNotRun(t, marker)
	if rep.PostCommit.OtherBinary != other {
		t.Fatalf("OtherBinary = %q, want %q", rep.PostCommit.OtherBinary, other)
	}
	if want := "hook runs a different binary: " + other; rep.PostCommit.BinaryError != want {
		t.Fatalf("BinaryError = %q, want %q", rep.PostCommit.BinaryError, want)
	}
}

func TestHookHealthOwnBinaryOK(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCommitHook(root, exe); err != nil {
		t.Fatal(err)
	}
	rep := AllHooksStatus(root)
	if rep.PostCommit.OtherBinary != "" || rep.PostCommit.BinaryError != "" || !rep.PostCommit.Healthy() {
		t.Fatalf("own binary hook = %+v, want healthy with no warning", rep.PostCommit)
	}
	for _, c := range gitHooksDoctorChecks(root) {
		if c.Status != "ok" {
			t.Fatalf("doctor check = %+v, want ok", c)
		}
	}
}

func TestHookHealthMissingBinary(t *testing.T) {
	t.Parallel()
	root := newRepo(t)
	missing := filepath.Join(t.TempDir(), "gone", "graphlume")
	if _, err := InstallCommitHook(root, missing); err != nil {
		t.Fatal(err)
	}
	rep := AllHooksStatus(root)
	if !rep.PostCommit.BinaryMissing || rep.PostCommit.OtherBinary != "" {
		t.Fatalf("missing binary hook = %+v, want BinaryMissing and no OtherBinary", rep.PostCommit)
	}
}
