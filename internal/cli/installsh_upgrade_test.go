package cli

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// An upgrade while a serve or watch runs: install.sh writes the new binary
// beside the old one and renames it into place, so the running process keeps
// the file it started from (its open file still reads the old bytes) and the
// path names the new version. Writing into the old file instead fails on
// Linux with "text file busy" and gets the running process killed on macOS.
// The `install` stand-in fails, as on a machine without it, so the result
// does not depend on how this machine's install(1) replaces a file.
func TestInstallShUpgradeWhileRunning(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk", "uname"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}

	dest := filepath.Join(t.TempDir(), "bin")
	installed := filepath.Join(dest, "graphlume")
	install := func(version string) {
		t.Helper()
		release, _, _, _ := installShRelease(t, version)
		bin := t.TempDir()
		writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, ""), "#!/bin/sh\n"))
		writeStub(t, bin, "install", "exit 1\n")
		out, err := runInstallSh(t, bin, nil, "--dir", dest, "--version", version)
		if err != nil {
			t.Fatalf("install.sh %s failed: %v\n%s", version, err, out)
		}
	}

	install("v1.0.0")
	running, err := os.Open(installed) //nolint:gosec // the stand-in this test just installed
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = running.Close() }()
	before, err := running.Stat()
	if err != nil {
		t.Fatal(err)
	}

	install("v2.0.0")

	after, err := os.Stat(installed)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Errorf("the upgrade wrote into the file the running process holds; want a new file renamed into place")
	}
	held, err := io.ReadAll(running)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(held), "v1.0.0") || strings.Contains(string(held), "v2.0.0") {
		t.Errorf("the running process's file changed under it:\n%s", held)
	}
	if after.Mode().Perm()&0o100 == 0 {
		t.Errorf("%s is %v after the upgrade, want executable", installed, after.Mode())
	}
	ran, err := exec.Command(installed, "version").CombinedOutput() //nolint:gosec // the stand-in this test just installed
	if err != nil || !strings.Contains(string(ran), "v2.0.0") {
		t.Errorf("the path does not run the new version: %v\n%s", err, ran)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "graphlume" {
			if e.Name() != "gl" {
				t.Errorf("the upgrade left %s in %s", e.Name(), dest)
			}
		}
	}
}
