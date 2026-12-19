package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestMergeMCPConfigAddsServerToEmptyFile(t *testing.T) {
	parallelTest(t)
	spec := agentServerSpec{Name: "graphlume", Command: "graphlume", Args: []string{"serve", "--project", "/repo"}}

	out, err := mergeMCPConfig(nil, "graphlume", spec)
	if err != nil {
		t.Fatalf("mergeMCPConfig: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	servers, ok := got["mcpServers"].(map[string]any)
	if !ok {
		t.Fatalf("mcpServers missing from %s", out)
	}
	if _, ok := servers["graphlume"]; !ok {
		t.Fatalf("graphlume entry missing from %s", out)
	}
}

func TestMergeMCPConfigPreservesUnrelatedServers(t *testing.T) {
	parallelTest(t)
	existing := []byte(`{"mcpServers":{"other":{"command":"other-server"}},"theme":"dark"}`)
	spec := agentServerSpec{Name: "graphlume", Command: "graphlume", Args: []string{"serve"}}

	out, err := mergeMCPConfig(existing, "graphlume", spec)
	if err != nil {
		t.Fatalf("mergeMCPConfig: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if got["theme"] != "dark" {
		t.Errorf("unrelated top-level key was dropped: %s", out)
	}
	servers := got["mcpServers"].(map[string]any)
	if _, ok := servers["other"]; !ok {
		t.Errorf("unrelated server was dropped: %s", out)
	}
	if _, ok := servers["graphlume"]; !ok {
		t.Errorf("graphlume was not added: %s", out)
	}
}

func TestMergeMCPConfigRejectsMalformedJSON(t *testing.T) {
	parallelTest(t)
	spec := agentServerSpec{Name: "graphlume", Command: "graphlume"}

	if _, err := mergeMCPConfig([]byte("{not json"), "graphlume", spec); err == nil {
		t.Fatal("expected an error on malformed existing config, got nil")
	}
}

func TestClaudeDesktopPath(t *testing.T) {
	parallelTest(t)
	fakeHome := filepath.Join(string(filepath.Separator), "fake", "home")
	got := claudeDesktopPath(fakeHome)
	if got == "" {
		t.Fatal("claudeDesktopPath returned empty string")
	}
	switch runtime.GOOS {
	case "windows":
		if !strings.Contains(got, "Claude") || !strings.HasSuffix(got, "claude_desktop_config.json") {
			t.Errorf("unexpected windows path: %s", got)
		}
	case "darwin":
		want := filepath.Join(fakeHome, "Library", "Application Support", "Claude", "claude_desktop_config.json")
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	default:
		if !strings.Contains(got, "Claude") || !strings.HasSuffix(got, "claude_desktop_config.json") {
			t.Errorf("unexpected unix path: %s", got)
		}
	}
}

func TestInjectAgentGuidance(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)

	// With agentsMD, creates AGENTS.md, which most agents read, when no file exists
	if err := injectAgentGuidance(cmd, root, false, true); err != nil {
		t.Fatalf("injectAgentGuidance: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read created AGENTS.md: %v", err)
	}
	if !strings.Contains(string(content), agentGuidanceOpen) {
		t.Fatalf("guidance marker missing from AGENTS.md:\n%s", content)
	}
	// It does not scatter a file per agent into the project.
	for _, name := range []string{".cursorrules", "CLAUDE.md", "GEMINI.md"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			t.Errorf("%s was created; only files that already exist are updated", name)
		}
	}

	// Re-running does not duplicate
	out.Reset()
	if err := injectAgentGuidance(cmd, root, false, true); err != nil {
		t.Fatalf("re-inject guidance: %v", err)
	}
	if !strings.Contains(out.String(), "already present") {
		t.Errorf("expected 'already present', got %s", out.String())
	}

	// Without agentsMD, AGENTS.md is not created
	root2 := t.TempDir()
	out.Reset()
	if err := injectAgentGuidance(cmd, root2, false, false); err != nil {
		t.Fatalf("injectAgentGuidance without agentsMD: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root2, "AGENTS.md")); err == nil {
		t.Error("AGENTS.md was created without agentsMD")
	}
}

func TestInstallOnlyClientFilter(t *testing.T) {
	parallelTest(t)
	if !matchClient("Claude Code", []string{"claude-code"}) {
		t.Error("expected match for Claude Code with claude-code")
	}
	if !matchClient("VS Code (Copilot)", []string{"vscode"}) {
		t.Error("expected match for VS Code with vscode")
	}
	if matchClient("Cursor", []string{"claude-code"}) {
		t.Error("did not expect match for Cursor with claude-code")
	}
}

// CLI end-to-end C1: install replaced a customised entry whole, so an "env"
// and an argument the user had added were lost on every run.
func TestMergeMCPConfigKeepsWhatTheUserAddedToTheEntry(t *testing.T) {
	parallelTest(t)
	existing := []byte(`{"mcpServers":{"graphlume":{"command":"/old/path/graphlume","args":["serve","--custom-flag","--profile","full"],"env":{"MINE":"1"},"timeout":30}}}`)
	spec := agentServerSpec{Name: "graphlume", Command: "/new/graphlume", Args: []string{"serve", "--profile", "standard"}}
	out, err := mergeMCPConfig(existing, "graphlume", spec)
	if err != nil {
		t.Fatalf("mergeMCPConfig: %v", err)
	}
	var got struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
			Timeout int               `json:"timeout"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	e := got.MCPServers["graphlume"]
	if e.Command != "/new/graphlume" || strings.Join(e.Args, " ") != "serve --profile standard --custom-flag" {
		t.Errorf("command %q args %v, want the new command and serve --profile standard --custom-flag", e.Command, e.Args)
	}
	if e.Env["MINE"] != "1" || e.Timeout != 30 {
		t.Errorf("the user's env or timeout was dropped:\n%s", out)
	}
}

// CLI end-to-end C3: install wrote through a 0444 config file.
func TestInstallLeavesAReadOnlyConfigAlone(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("permission bits")
	}
	home, root := t.TempDir(), t.TempDir()
	path := filepath.Join(root, ".mcp.json")
	const body = `{"mcpServers":{}}`
	if err := os.WriteFile(path, []byte(body), 0o444); err != nil {
		t.Fatal(err)
	}
	spec := agentServerSpec{Name: "graphlume", Command: "graphlume", Args: []string{"serve"}}
	results, err := installClients(home, root, spec, true, false, true, nil)
	if err != nil {
		t.Fatalf("installClients: %v", err)
	}
	found := false
	for _, r := range results {
		if r.Path == path {
			found = true
			if r.Action != "manual" {
				t.Errorf("a read-only %s was %s", path, r.Action)
			}
		}
	}
	if !found {
		t.Fatalf("no result for %s: %+v", path, results)
	}
	if b, _ := os.ReadFile(path); string(b) != body {
		t.Errorf("the read-only file was rewritten: %s", b)
	}
}
