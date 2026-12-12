package packaging

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestClaudePluginManifest(t *testing.T) {
	data, err := fs.ReadFile(Skills, "claude-plugin/.claude-plugin/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Version     string `json:"version"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("plugin.json is not valid JSON: %v", err)
	}
	if m.Name == "" || m.Description == "" || m.Version == "" {
		t.Errorf("plugin.json needs name, description and version: %+v", m)
	}
}

func TestClaudePluginMCPEntry(t *testing.T) {
	data, err := fs.ReadFile(Skills, "claude-plugin/.mcp.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Servers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf(".mcp.json is not valid JSON: %v", err)
	}
	// The Claude directory wants the server started from a file inside the
	// plugin, with plain arguments; the launcher runs the installed graphlume.
	// It goes through sh because embedded files are written without the
	// executable bit.
	const launcher = "scripts/graphlume-mcp"
	s, ok := m.Servers["graphlume"]
	if !ok || s.Command != "sh" || len(s.Args) < 2 || s.Args[0] != "${CLAUDE_PLUGIN_ROOT}/"+launcher || s.Args[len(s.Args)-1] != "serve" {
		t.Errorf("mcp entry must run `sh ${CLAUDE_PLUGIN_ROOT}/%s ... serve`: %+v", launcher, m.Servers)
	}
	script, err := fs.ReadFile(Skills, "claude-plugin/"+launcher)
	if err != nil {
		t.Fatalf("the launcher %s is not in the plugin: %v", launcher, err)
	}
	for _, want := range []string{"#!/bin/sh", `exec "$candidate" "$@"`, "exit 127"} {
		if !strings.Contains(string(script), want) {
			t.Errorf("%s lacks %q", launcher, want)
		}
	}
}

func TestExplorerSubagentFrontmatter(t *testing.T) {
	data, err := fs.ReadFile(Skills, "claude-plugin/agents/graphlume-explorer.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		t.Fatal("agent file must start with YAML frontmatter")
	}
	fm, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		t.Fatal("frontmatter is not closed")
	}
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Tools       string `yaml:"tools"`
	}
	if err := yaml.Unmarshal([]byte(fm), &meta); err != nil {
		t.Fatalf("frontmatter is not valid YAML: %v", err)
	}
	if meta.Name != "graphlume-explorer" {
		t.Errorf("name = %q", meta.Name)
	}
	if meta.Description == "" || strings.TrimSpace(body) == "" {
		t.Error("description and system prompt must not be empty")
	}
	var tools []string
	for _, tl := range strings.Split(meta.Tools, ",") {
		tools = append(tools, strings.TrimSpace(tl))
	}
	hasRead, hasMCP := false, false
	for _, tl := range tools {
		switch {
		case tl == "Read":
			hasRead = true
		case strings.HasPrefix(tl, "mcp__") && strings.HasSuffix(tl, "__graphlume"):
			hasMCP = true
		default:
			t.Errorf("tool %q is not allowed: only Read and the GraphLume MCP tool", tl)
		}
	}
	if !hasRead || !hasMCP {
		t.Errorf("tools must include Read and the GraphLume tool: %v", tools)
	}
	for _, w := range []string{"UNKNOWN", "UNRELIABLE", "UNVERIFIED", "INCOMPLETE", "AMBIGUOUS"} {
		if !strings.Contains(body, w) {
			t.Errorf("prompt must mention %s", w)
		}
	}
}
