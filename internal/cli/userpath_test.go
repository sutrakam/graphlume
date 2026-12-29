package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func mkNode(t *testing.T, nvm, version string) string {
	t.Helper()
	bin := filepath.Join(nvm, "versions", "node", version, "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // G306: a stand-in program
		t.Fatal(err)
	}
	return bin
}

// TestToolsOfAShellProfileAreFound: over plain SSH, node and cargo were
// installed and not on PATH, and every compiler pass was skipped.
func TestToolsOfAShellProfileAreFound(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PATH is not extended on Windows")
	}
	home := t.TempDir()
	nvm := filepath.Join(home, ".nvm")
	mkNode(t, nvm, "v9.11.2")
	newest := mkNode(t, nvm, "v26.15.1")
	lts := mkNode(t, nvm, "v22.23.5")
	cargo := filepath.Join(home, ".cargo", "bin")
	if err := os.MkdirAll(cargo, 0o750); err != nil {
		t.Fatal(err)
	}

	if got := nvmNodeBin(nvm); got != newest {
		t.Errorf("without a default nvm gives %q, want the newest %q", got, newest)
	}
	if err := os.MkdirAll(filepath.Join(nvm, "alias"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nvm, "alias", "default"), []byte("22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := nvmNodeBin(nvm); got != lts {
		t.Errorf("nvm gives %q, want the default %q", got, lts)
	}

	got := filepath.SplitList(extendedPath("/usr/bin:/bin", userToolDirs(home)))
	if strings.Join(got[:2], ":") != "/usr/bin:/bin" {
		t.Errorf("the user's own PATH no longer comes first: %v", got)
	}
	joined := strings.Join(got, ":") + ":"
	for _, want := range []string{cargo, lts} {
		if strings.Count(joined, want+":") != 1 {
			t.Errorf("%s is not on the path once: %v", want, got)
		}
	}
	if strings.Contains(joined, ".volta") {
		t.Errorf("a folder that does not exist was added: %v", got)
	}
	if again := extendedPath(strings.Join(got, ":"), userToolDirs(home)); again != strings.Join(got, ":") {
		t.Errorf("extending twice changed the path: %s", again)
	}
}

// TestNoVersionManagerShimIsAdded: a shim runs the version the repository
// being indexed names, so the repository would choose the program.
func TestNoVersionManagerShimIsAdded(t *testing.T) {
	home := t.TempDir()
	shims := []string{
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".asdf", "shims"),
		filepath.Join(home, ".local", "share", "mise", "shims"),
	}
	real := filepath.Join(home, ".asdf", "installs", "nodejs", "22.1.0", "bin")
	for _, d := range append([]string{real}, shims...) {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "node"), []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // G306: a stand-in program
			t.Fatal(err)
		}
	}
	got := strings.Join(userToolDirs(home), "\n")
	for _, d := range shims {
		if strings.Contains(got, d) {
			t.Errorf("a shim folder is searched: %s", d)
		}
	}
	if !strings.Contains(got, real) {
		t.Errorf("the installed Node is not searched:\n%s", got)
	}
}
