package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// installShGL runs install.sh into a fresh dest, after prepare has set it up,
// and returns dest and the installer's output.
func installShGL(t *testing.T, prepare func(dest string), args ...string) (string, string) {
	t.Helper()
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	for _, tool := range []string{"sh", "tar", "awk", "uname", "ln"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	dest := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(dest)
	}
	release, _, _, _ := installShRelease(t, "v1.0.0")
	bin := t.TempDir()
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, ""), "#!/bin/sh\n"))
	out, err := runInstallSh(t, bin, nil, append([]string{"--dir", dest, "--version", "v1.0.0"}, args...)...)
	if err != nil {
		t.Fatalf("install.sh failed: %v\n%s", err, out)
	}
	return dest, string(out)
}

// A fresh install adds gl, a link to graphlume, and --uninstall takes it away.
func TestInstallShLinksGL(t *testing.T) {
	skipUnlessSlow(t)
	dest, instOut := installShGL(t, nil)
	gl := filepath.Join(dest, "gl")
	target, err := os.Readlink(gl)
	if err != nil || target != "graphlume" {
		t.Fatalf("gl is not a link to graphlume: %q, %v\n%s", target, err, instOut)
	}
	ran, err := exec.Command(gl, "version").CombinedOutput() //nolint:gosec // the stand-in this test just installed
	if err != nil || !strings.Contains(string(ran), "v1.0.0") {
		t.Errorf("gl does not run graphlume: %v\n%s", err, ran)
	}

	bin := t.TempDir()
	out, err := runInstallSh(t, bin, nil, "--uninstall", "--dir", dest)
	if err != nil {
		t.Fatalf("uninstall: %v\n%s", err, out)
	}
	if _, err := os.Lstat(gl); !os.IsNotExist(err) {
		t.Errorf("--uninstall left gl: %v\n%s", err, out)
	}
}

// A gl that is not GraphLume's is never replaced, and the install still
// succeeds, saying why gl was skipped.
func TestInstallShKeepsForeignGL(t *testing.T) {
	skipUnlessSlow(t)
	const foreign = "#!/bin/sh\necho someone else\n"
	dest, out := installShGL(t, func(dest string) {
		if err := os.WriteFile(filepath.Join(dest, "gl"), []byte(foreign), 0o755); err != nil {
			t.Fatal(err)
		}
	})
	got, err := os.ReadFile(filepath.Join(dest, "gl")) //nolint:gosec // test file
	if err != nil || string(got) != foreign {
		t.Errorf("the existing gl was changed: %v\n%s", err, got)
	}
	if !strings.Contains(out, "skipping gl") {
		t.Errorf("no word on skipping gl:\n%s", out)
	}
	bin := t.TempDir()
	if out, err := runInstallSh(t, bin, nil, "--uninstall", "--dir", dest); err != nil {
		t.Fatalf("uninstall: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dest, "gl")); err != nil {
		t.Errorf("--uninstall removed a gl that is not ours: %v", err)
	}
}

// --no-short-name installs graphlume alone.
func TestInstallShNoShortName(t *testing.T) {
	skipUnlessSlow(t)
	dest, _ := installShGL(t, nil, "--no-short-name")
	if _, err := os.Lstat(filepath.Join(dest, "gl")); !os.IsNotExist(err) {
		t.Errorf("--no-short-name still added gl: %v", err)
	}
}

// With the install directory on PATH under another spelling (a link to it),
// gl found there is the gl just linked: no note that another gl comes first.
func TestInstallShNoFalsePathNote(t *testing.T) {
	skipUnlessSlow(t)
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is the macOS and Linux installer")
	}
	base := t.TempDir()
	dest := filepath.Join(base, "bin")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias-bin")
	if err := os.Symlink(dest, alias); err != nil {
		t.Fatal(err)
	}
	release, _, _, _ := installShRelease(t, "v1.0.0")
	bin := t.TempDir()
	writeStub(t, bin, "curl", strings.TrimPrefix(serveCurl(release, ""), "#!/bin/sh\n"))
	path := "PATH=" + alias + string(os.PathListSeparator) + bin + string(os.PathListSeparator) + hostTools(t)
	out, err := runInstallSh(t, bin, []string{path}, "--dir", alias, "--version", "v1.0.0")
	if err != nil {
		t.Fatalf("install.sh failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "comes before") {
		t.Errorf("false note about another gl on PATH:\n%s", out)
	}
	if !strings.Contains(out, "linked ") {
		t.Errorf("gl was not linked:\n%s", out)
	}
}
