package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// TestEveryInstallTargetMatchesItsGolden (audit 13): for every client
// `install --list` names, the file GraphLume writes, its top-level key and the
// shape of the entry, as written into a missing file, byte for byte against
// testdata/install_targets.golden; and the manual steps for the rest. A change
// to any target shows up here, to be checked against that client's docs
// (each target's Docs link) before the golden is rewritten with
// GRAPHLUME_UPDATE_GOLDEN=1.
func TestEveryInstallTargetMatchesItsGolden(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the golden holds the darwin and linux targets; Windows adds Visual Studio, drops Zed and keeps Devin and Goose under %APPDATA%")
	}
	base := t.TempDir()
	home, root := filepath.Join(base, "home"), filepath.Join(base, "repo")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KIMI_CODE_HOME", "")
	// The paths that differ between darwin and linux, by the helpers that
	// choose them, so one golden serves both.
	tokens := strings.NewReplacer(
		claudeDesktopPath(home), "<CLAUDE_DESKTOP_CONFIG>",
		vsCodeUserDir(home), "<VSCODE_USER_DIR>",
		root, "<REPO>",
		home, "<HOME>",
	)
	spec := agentServerSpec{Name: agentMCPName, Command: "graphlume", Args: []string{"serve", "--root", "/path/to/repo"}}

	var b strings.Builder
	targets := 0
	for _, c := range listedClientsAll(home, root) {
		targets++
		data, err := mergeClientConfig(c, nil, spec)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		key := c.Key
		switch c.Format {
		case fmtCodexTOML:
			key = "[mcp_servers." + agentMCPName + "]"
		case fmtGooseYAML:
			key = "extensions"
		case fmtContinueYAML:
			key = "mcpServers (a file of its own)"
		}
		fmt.Fprintf(&b, "== %s (--client %s)\npath: %s\nkey: %s\n", c.Name, clientShortName(c.Name), filepath.ToSlash(tokens.Replace(c.Path)), key)
		if c.OnlyIfExists {
			b.WriteString("only when the file exists\n")
		}
		if c.Hook != nil {
			fmt.Fprintf(&b, "hook: %s (%s)\n", filepath.ToSlash(tokens.Replace(c.Hook.Path)), c.Hook.Matcher)
		}
		b.WriteString(strings.TrimRight(string(data), "\n") + "\n\n")
	}
	for _, m := range manualClients() {
		fmt.Fprintf(&b, "== %s (manual)\n%s\n\n", m.Name, m.Step(spec))
	}
	if targets < 30 {
		t.Errorf("only %d targets", targets)
	}
	got := b.String()

	golden := filepath.Join("testdata", "install_targets.golden")
	if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (GRAPHLUME_UPDATE_GOLDEN=1 writes it): %v", err)
	}
	if got != string(want) {
		t.Errorf("install targets differ from %s (check the client's docs, then GRAPHLUME_UPDATE_GOLDEN=1 rewrites it):\n%s", golden, got)
	}
}

// listedClientsAll is every target in name order, the ones `install --list`
// hides because they are only updated (earlier paths) included.
func listedClientsAll(home, root string) []mcpClient {
	all := mcpClients(home, root)
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all
}
