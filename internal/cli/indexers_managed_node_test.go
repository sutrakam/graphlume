package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// noNodeTSRepo is a TypeScript project on a machine with no Node.js: PATH
// holds an empty directory, and toolchains go to a temp dir.
func noNodeTSRepo(t *testing.T) string {
	t.Helper()
	if !indexer.ManagedNodeAvailable() {
		t.Skip("no managed Node for this platform")
	}
	root := isolate(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv(indexer.ToolchainDirEnv, t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"x","version":"1.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.ts"), []byte("export const a = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// With no Node at all, --managed-node must fetch GraphLume's Node before the
// indexers that need it are planned; otherwise they stay "node is not
// installed" and nothing is ever downloaded. In a test the fetch is refused
// by the network guard, which proves it was attempted.
func TestIndexersInstallManagedNodeFetchesNodeWhenNoneIsInstalled(t *testing.T) {
	root := noNodeTSRepo(t)
	t.Setenv(download.OfflineEnv, "")
	t.Setenv(download.TestNetworkEnv, "")
	out, _ := run(t, root, "indexers", "install", "--yes", "--managed-node")
	if !strings.Contains(out, "Node.js was not installed") || !strings.Contains(out, "tried to reach the network") {
		t.Fatalf("Node.js download was not attempted:\n%s", out)
	}
}

// Offline, the same run downloads nothing and says it is because of
// GRAPHLUME_OFFLINE, not merely that node is missing.
func TestIndexersInstallManagedNodeOfflineSaysWhy(t *testing.T) {
	root := noNodeTSRepo(t)
	t.Setenv(download.OfflineEnv, "1")
	out, _ := run(t, root, "indexers", "install", "--yes", "--managed-node")
	if !strings.Contains(out, download.OfflineEnv) {
		t.Fatalf("offline reason missing:\n%s", out)
	}
}

// H3: --json is no reason to skip the Node the user asked for with
// --managed-node. In a test the fetch is refused by the network guard, and
// the command says so with a non-zero exit.
func TestIndexersInstallManagedNodeJSONStillFetches(t *testing.T) {
	root := noNodeTSRepo(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv(download.OfflineEnv, "")
	t.Setenv(download.TestNetworkEnv, "")
	out, err := run(t, root, "--json", "indexers", "install", "--yes", "--managed-node")
	if err == nil || !strings.Contains(err.Error(), "tried to reach the network") {
		t.Fatalf("err = %v, want the refused Node download\n%s", err, out)
	}
}

// H3: managed_node is recorded in the user config only once the Node is
// installed: an offline run leaves the config as it was, and fails.
func TestIndexersInstallManagedNodeOfflineLeavesConfigAlone(t *testing.T) {
	root := noNodeTSRepo(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv(download.OfflineEnv, "1")
	out, err := run(t, root, "indexers", "install", "--yes", "--managed-node")
	if err == nil {
		t.Fatalf("offline --managed-node exited 0:\n%s", out)
	}
	path, perr := config.UserConfigPath()
	if perr != nil {
		t.Fatal(perr)
	}
	if b, rerr := os.ReadFile(path); rerr == nil && strings.Contains(string(b), "managed_node") { //nolint:gosec // test temp path
		t.Fatalf("managed_node recorded before any Node was installed:\n%s", b)
	}
}

// H3: an indexer that could not be installed is a failed install, whatever
// accuracy.mode says.
func TestIndexersInstallFailsWhenAnIndexerCannotBeInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stands in for node")
	}
	root := isolate(t)
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv(indexer.ToolchainDirEnv, t.TempDir())
	t.Setenv(download.OfflineEnv, "")
	t.Setenv(download.TestNetworkEnv, "")
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\necho v24.22.3\n"), 0o755); err != nil { //nolint:gosec // test stand-in executable
		t.Fatal(err)
	}
	for name, body := range map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n", "a.py": "x = 1\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// No --yes and no terminal: the install is refused for want of consent.
	out, err := run(t, root, "indexers", "install")
	if err == nil {
		t.Fatalf("an indexer that was not installed exited 0:\n%s", out)
	}
}
