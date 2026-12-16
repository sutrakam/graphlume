package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// windowsCopyDir lays out what install.ps1 -ShortName leaves: graphlume.exe,
// a copy named gl.exe and, with marker, the marker that says the copy is ours.
func windowsCopyDir(t *testing.T, marker bool) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"graphlume.exe": "new", "gl.exe": "old"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil { //nolint:gosec // stand-in binaries
			t.Fatal(err)
		}
	}
	if marker {
		if err := os.WriteFile(filepath.Join(dir, shortCopyMarker), []byte("x"), 0o644); err != nil { //nolint:gosec // test file
			t.Fatal(err)
		}
	}
	return dir
}

// Run as the gl.exe copy, GraphLume still writes graphlume.exe into hooks and
// upgrades graphlume.exe.
func TestCanonicalExecutableWindowsCopy(t *testing.T) {
	parallelTest(t)
	dir := windowsCopyDir(t, true)
	if got := canonicalExecutable(filepath.Join(dir, "gl.exe")); got != filepath.Join(dir, "graphlume.exe") {
		t.Errorf("with marker: %q, want graphlume.exe", got)
	}
	dir = windowsCopyDir(t, false)
	if got := canonicalExecutable(filepath.Join(dir, "gl.exe")); filepath.Base(got) != "gl.exe" {
		t.Errorf("without marker a gl.exe is not ours to rename: %q", got)
	}
}

// After graphlume.exe is replaced, the gl.exe copy is brought to the same
// bytes; with no marker, no gl.exe is written or touched.
func TestRefreshShortCopy(t *testing.T) {
	parallelTest(t)
	dir := windowsCopyDir(t, true)
	if err := refreshShortCopy(filepath.Join(dir, "graphlume.exe")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "gl.exe")); string(b) != "new" { //nolint:gosec // test file
		t.Errorf("gl.exe = %q after the refresh, want the new binary", b)
	}
	dir = windowsCopyDir(t, false)
	if err := refreshShortCopy(filepath.Join(dir, "graphlume.exe")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "gl.exe")); string(b) != "old" { //nolint:gosec // test file
		t.Errorf("a gl.exe that is not ours changed: %q", b)
	}
}

// clean --self removes the gl.exe copy and its marker with graphlume.exe.
func TestCleanSelfRemovesShortCopy(t *testing.T) {
	dir := windowsCopyDir(t, true)
	old := selfExecutable
	selfExecutable = func() (string, error) { return filepath.Join(dir, "graphlume.exe"), nil }
	t.Cleanup(func() { selfExecutable = old })
	if _, _, err := cleanBinarySelf(false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"graphlume.exe", "gl.exe", shortCopyMarker} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s left behind: %v", name, err)
		}
	}
}
