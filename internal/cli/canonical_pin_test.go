package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// linkedInstall is graphlume with a gl link beside it, as install.sh leaves it.
func linkedInstall(t *testing.T) (dir, exe, gl string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir = t.TempDir()
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	exe = filepath.Join(dir, "graphlume")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil { //nolint:gosec // stand-in
		t.Fatal(err)
	}
	gl = filepath.Join(dir, "gl")
	if err := os.Symlink("graphlume", gl); err != nil {
		t.Fatal(err)
	}
	return dir, exe, gl
}

// `gl upgrade` replaces graphlume and leaves the gl link pointing at it.
func TestUpgradeViaGLSymlinkReplacesTarget(t *testing.T) {
	parallelTest(t)
	dir, exe, gl := linkedInstall(t)
	target, err := upgradeExecutableFrom(gl)
	if err != nil || target != exe {
		t.Fatalf("upgrade target = %q, %v; want %q", target, err, exe)
	}
	staged := filepath.Join(dir, ".graphlume-upgrade-x")
	if err := os.WriteFile(staged, []byte("new"), 0o755); err != nil { //nolint:gosec // stand-in
		t.Fatal(err)
	}
	if err := swapBinary(target, staged, runtime.GOOS); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(gl); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("gl is no longer a link: %v", err)
	}
	if b, _ := os.ReadFile(gl); string(b) != "new" { //nolint:gosec // test file
		t.Errorf("gl runs %q after the upgrade, want the new binary", b)
	}
}

// The service started through gl runs graphlume, also as install.ps1's copy.
func TestServiceUnitUsesCanonical(t *testing.T) {
	parallelTest(t)
	_, exe, gl := linkedInstall(t)
	if got := serviceExecutableFrom(gl); got != exe {
		t.Errorf("service runs %q, want %q", got, exe)
	}
	dir := windowsCopyDir(t, true)
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	if got := serviceExecutableFrom(filepath.Join(dir, "gl.exe")); got != filepath.Join(dir, "graphlume.exe") {
		t.Errorf("service through the gl.exe copy runs %q, want graphlume.exe", got)
	}
}

// With graphlume not on PATH, a rewritten command names graphlume's path,
// never the gl link it was started through.
func TestHookBinaryCanonical(t *testing.T) {
	parallelTest(t)
	_, exe, gl := linkedInstall(t)
	notFound := func(string) (string, error) { return "", os.ErrNotExist }
	if got := hookBinaryFrom(notFound, gl); got != exe {
		t.Errorf("hookBinary = %q, want %q", got, exe)
	}
	found := func(string) (string, error) { return exe, nil }
	if got := hookBinaryFrom(found, gl); got != "graphlume" {
		t.Errorf("hookBinary on PATH = %q, want graphlume", got)
	}
}
