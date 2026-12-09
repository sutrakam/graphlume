package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pluginSetupArgs reads the argument line an editor plugin runs from the
// marker `graphlume-setup-args:` in its source, so the test exercises the
// exact call the plugin makes.
func pluginSetupArgs(t *testing.T, rel string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", rel))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if _, rest, ok := strings.Cut(line, "graphlume-setup-args:"); ok {
			f := strings.Fields(rest)
			if len(f) < 2 || f[0] != "setup" {
				t.Fatalf("%s: marker must start with setup, got %q", rel, rest)
			}
			return f
		}
	}
	t.Fatalf("%s has no graphlume-setup-args marker", rel)
	return nil
}

func assertPluginWritesConfig(t *testing.T, plugin string, preDir func(home string) string, cfgPath func(home string) string) {
	home := isolateHome(t)
	root := isolate(t)
	if err := os.MkdirAll(preDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	args := pluginSetupArgs(t, plugin)
	if out, err := run(t, root, args...); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	b, err := os.ReadFile(cfgPath(home))
	if err != nil {
		t.Fatalf("the plugin's setup call wrote no config: %v", err)
	}
	var cfg struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	e, ok := cfg.MCPServers["graphlume"]
	if !ok || e["command"] == nil {
		t.Fatalf("no graphlume entry in %s:\n%s", cfgPath(home), b)
	}
}

func TestSetupJetBrains(t *testing.T) {
	assertPluginWritesConfig(t, "editors/jetbrains/src/main/kotlin/dev/graphlume/SetupAction.kt",
		func(h string) string { return filepath.Join(h, ".junie") },
		func(h string) string { return filepath.Join(h, ".junie", "mcp", "mcp.json") })
}

func TestSetupNeovim(t *testing.T) {
	assertPluginWritesConfig(t, "editors/nvim/lua/graphlume/init.lua",
		func(h string) string { return filepath.Join(h, ".config", "mcphub") },
		func(h string) string { return filepath.Join(h, ".config", "mcphub", "servers.json") })
}
