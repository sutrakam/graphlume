package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexTOMLQuotedAndInline(t *testing.T) {
	parallelTest(t)
	moved := testSpec
	moved.Args = []string{"--project", "/elsewhere", "serve"}
	cases := []struct {
		name, in string
		// afterMerge: the file after replacing in place; afterUnmerge: after removal
		afterMerge, afterUnmerge string
	}{
		{
			name:         "quoted key",
			in:           "model = \"x\"\n\n[mcp_servers.\"graphlume\"]\ncommand = \"old\"\n\n[profiles.p]\nmodel = \"y\"\n",
			afterMerge:   "model = \"x\"\n\n[mcp_servers.graphlume]\ncommand = \"graphlume\"\nargs = [\"--project\", \"/elsewhere\", \"serve\"]\n\n[profiles.p]\nmodel = \"y\"\n",
			afterUnmerge: "model = \"x\"\n\n[profiles.p]\nmodel = \"y\"\n",
		},
		{
			name:         "spaced dots",
			in:           "[ mcp_servers . graphlume ]\ncommand = \"old\"\n\n[mcp_servers.other]\ncommand = \"o\"\n",
			afterMerge:   "[mcp_servers.graphlume]\ncommand = \"graphlume\"\nargs = [\"--project\", \"/elsewhere\", \"serve\"]\n\n[mcp_servers.other]\ncommand = \"o\"\n",
			afterUnmerge: "[mcp_servers.other]\ncommand = \"o\"\n",
		},
		{
			name:         "entry inside mcp_servers",
			in:           "[mcp_servers]\ngraphlume = { command = \"old\" }\nother = { command = \"o\" }\n",
			afterMerge:   "[mcp_servers]\ngraphlume = { command = \"graphlume\", args = [\"--project\", \"/elsewhere\", \"serve\"] }\nother = { command = \"o\" }\n",
			afterUnmerge: "[mcp_servers]\nother = { command = \"o\" }\n",
		},
		{
			name:         "one-line mcp_servers",
			in:           "mcp_servers = { other = { command = \"o\" }, graphlume = { command = \"old\" } }\nmodel = \"x\"\n",
			afterMerge:   "mcp_servers = { other = { command = \"o\" }, graphlume = { command = \"graphlume\", args = [\"--project\", \"/elsewhere\", \"serve\"] } }\nmodel = \"x\"\n",
			afterUnmerge: "mcp_servers = { other = { command = \"o\" } }\nmodel = \"x\"\n",
		},
		{
			name:         "dotted keys",
			in:           "mcp_servers.graphlume = { command = \"old\" }\nmodel = \"x\"\n",
			afterMerge:   "mcp_servers.graphlume = { command = \"graphlume\", args = [\"--project\", \"/elsewhere\", \"serve\"] }\nmodel = \"x\"\n",
			afterUnmerge: "model = \"x\"\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(mergeCodexTOML([]byte(c.in), moved)); got != c.afterMerge {
				t.Errorf("merge:\n%s\nwant:\n%s", got, c.afterMerge)
			}
			got, removed, err := unmergeCodexTOML([]byte(c.in), "graphlume")
			if err != nil || !removed || string(got) != c.afterUnmerge {
				t.Errorf("unmerge: removed=%v err=%v\n%s\nwant:\n%s", removed, err, got, c.afterUnmerge)
			}
		})
	}
}

func TestCodexTOMLSubTablesGoWithTheServer(t *testing.T) {
	parallelTest(t)
	cases := map[string]string{
		"table with env":   "[mcp_servers.graphlume]\ncommand = \"a\"\n\n[mcp_servers.graphlume.env]\nK = \"v\"\n\n[tail]\nx = 1\n",
		"inline then env":  "[mcp_servers]\ngraphlume = { command = \"a\" }\n\n[mcp_servers.graphlume.env]\nK = \"v\"\n\n[tail]\nx = 1\n",
		"dotted then env":  "mcp_servers.graphlume = { command = \"a\" }\n\n[mcp_servers.graphlume.env]\nK = \"v\"\n\n[tail]\nx = 1\n",
		"quoted env table": "[mcp_servers.\"graphlume\"]\ncommand = \"a\"\n[mcp_servers.\"graphlume\".env]\nK = \"v\"\n[tail]\nx = 1\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			got, removed, err := unmergeCodexTOML([]byte(in), "graphlume")
			if err != nil || !removed {
				t.Fatalf("removed=%v err=%v", removed, err)
			}
			if strings.Contains(string(got), "graphlume") || strings.Contains(string(got), "K = ") || !strings.Contains(string(got), "[tail]\nx = 1") {
				t.Errorf("unmerge left the server or lost the tail:\n%s", got)
			}
			out := string(mergeCodexTOML([]byte(in), testSpec))
			if strings.Contains(out, "K = ") || !strings.Contains(out, "[tail]\nx = 1") {
				t.Errorf("merge kept the old env or lost the tail:\n%s", out)
			}
		})
	}
}

func TestUninstallRemovesCodexEnvAndContinue(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	codex := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codex), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "model = \"x\"\n\n[mcp_servers.graphlume]\ncommand = \"graphlume\"\n\n[mcp_servers.graphlume.env]\nK = \"v\"\n\n[mcp_servers.other]\ncommand = \"o\"\n"
	if err := os.WriteFile(codex, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	cont := filepath.Join(root, ".continue", "mcpServers", "graphlume.yaml")
	if err := os.MkdirAll(filepath.Dir(cont), 0o755); err != nil {
		t.Fatal(err)
	}
	cy := "name: graphlume\nversion: 0.0.1\nschema: v1\nmcpServers:\n  - name: graphlume\n    command: graphlume\n    args: [serve]\n"
	if err := os.WriteFile(cont, []byte(cy), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanAgentConfigs(home, root, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(codex)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(got); strings.Contains(s, "graphlume") || strings.Contains(s, "K = ") || !strings.Contains(s, "[mcp_servers.other]") {
		t.Errorf("codex config after uninstall:\n%s", s)
	}
	if _, err := os.Stat(cont); !os.IsNotExist(err) {
		t.Errorf("Continue's file still exists: %v", err)
	}
}
