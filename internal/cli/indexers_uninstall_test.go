package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// TestIndexersUninstall: uninstall NAME removes every installed version of
// that one indexer or toolchain and nothing else, and refuses a name that is
// neither installed nor pinned. A 1.0 install of the same name under
// ~/.graphlume/bin goes too; HOME is isolated so the developer's own copy is
// never touched.
func TestIndexersUninstall(t *testing.T) {
	home := isolateHome(t)
	root := isolate(t)
	legacyDir := filepath.Join(home, ".graphlume", "bin")
	if err := os.MkdirAll(legacyDir, 0o750); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(legacyDir, "scip-go")
	if err := os.WriteFile(legacy, []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	keptLegacy := filepath.Join(legacyDir, "scip-python")
	if err := os.WriteFile(keptLegacy, []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	tc := t.TempDir()
	t.Setenv(indexer.ToolchainDirEnv, tc)
	for _, d := range []string{"scip-go@v1.0.0/bin", "scip-go@v0.9.0/bin", "node@20.0.0/bin", "scip-python@1.0.0/bin"} {
		if err := os.MkdirAll(filepath.Join(tc, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}

	out, err := run(t, root, "indexers", "uninstall", "scip-go")
	if err != nil {
		t.Fatalf("uninstall scip-go: %v\n%s", err, out)
	}
	if !strings.Contains(out, "scip-go@v1.0.0") || !strings.Contains(out, "scip-go@v0.9.0") {
		t.Errorf("output does not name the removed versions:\n%s", out)
	}
	if !strings.Contains(out, legacy) {
		t.Errorf("output does not name the removed 1.0 binary %s:\n%s", legacy, out)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("1.0 binary %s still there (err=%v)", legacy, err)
	}
	if _, err := os.Stat(keptLegacy); err != nil {
		t.Errorf("1.0 binary of another indexer was removed: %v", err)
	}
	for _, gone := range []string{"scip-go@v1.0.0", "scip-go@v0.9.0"} {
		if _, err := os.Stat(filepath.Join(tc, gone)); !os.IsNotExist(err) {
			t.Errorf("%s still there (err=%v)", gone, err)
		}
	}
	for _, kept := range []string{"node@20.0.0", "scip-python@1.0.0"} {
		if _, err := os.Stat(filepath.Join(tc, kept)); err != nil {
			t.Errorf("%s was removed: %v", kept, err)
		}
	}

	// A toolchain that is not an indexer works the same way.
	if out, err := run(t, root, "indexers", "uninstall", "node"); err != nil {
		t.Fatalf("uninstall node: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(tc, "node@20.0.0")); !os.IsNotExist(err) {
		t.Errorf("node@20.0.0 still there (err=%v)", err)
	}

	// Pinned but not installed: nothing to remove, not an error.
	if out, err := run(t, root, "indexers", "uninstall", "scip-go"); err != nil || !strings.Contains(out, "not installed") {
		t.Errorf("second uninstall: err=%v out=%q, want success saying not installed", err, out)
	}

	// Unknown name, and a name that tries to leave the toolchain folder.
	for _, bad := range []string{"no-such-tool", "../scip-python", "scip-python@1.0.0"} {
		if out, err := run(t, root, "indexers", "uninstall", bad); err == nil {
			t.Errorf("uninstall %q succeeded:\n%s", bad, out)
		}
	}
	if _, err := os.Stat(filepath.Join(tc, "scip-python@1.0.0")); err != nil {
		t.Errorf("scip-python@1.0.0 was removed by a refused name: %v", err)
	}
}

// TestIndexersUninstallIOFailureIsOperational: a toolchain folder that cannot
// be read is an operational failure (exit 3), not a usage mistake (2).
func TestIndexersUninstallIOFailureIsOperational(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a 000 folder")
	}
	isolateHome(t)
	root := isolate(t)
	tc := t.TempDir()
	t.Setenv(indexer.ToolchainDirEnv, tc)
	if err := os.Chmod(tc, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tc, 0o700) })
	_, err := run(t, root, "indexers", "uninstall", "scip-go")
	if err == nil {
		t.Fatal("uninstall with an unreadable toolchain folder succeeded")
	}
	if got := exitFor(err, false); got != exitCodeOperational {
		t.Errorf("exit %d, want %d (operational): %v", got, exitCodeOperational, err)
	}
}
