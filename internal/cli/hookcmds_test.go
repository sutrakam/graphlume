package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// registeredHookCommands reads every command hook in a Claude Code settings
// file, by event.
func registeredHookCommands(t *testing.T, path string) map[string][]string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	data, err := os.ReadFile(path) // #nosec G304 -- a test file
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := map[string][]string{}
	for event, entries := range doc.Hooks {
		for _, e := range entries {
			for _, h := range e.Hooks {
				if h.Type == "command" {
					out[event] = append(out[event], h.Command)
				}
			}
		}
	}
	return out
}

// TestEveryHookInitClaudeRegistersIsARealSubcommand (audit 14a): the 1.1.0
// build registered `hook post-tool` and `hook freshness` without having them.
// Every command `init --claude` writes into .claude/settings.json must name a
// runnable subcommand of this binary's command tree, with no word left over.
func TestEveryHookInitClaudeRegistersIsARealSubcommand(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init", "--claude"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cmds := registeredHookCommands(t, filepath.Join(root, ".claude", "settings.json"))
	for _, event := range []string{"PreToolUse", "PostToolUse", "SessionStart"} {
		if len(cmds[event]) == 0 {
			t.Errorf("no %s command hook registered: %v", event, cmds)
		}
	}
	tree := NewRoot()
	for event, list := range cmds {
		for _, c := range list {
			words := strings.Fields(c)
			if len(words) < 2 || words[0] != "graphlume" {
				t.Errorf("%s: %q does not run graphlume", event, c)
				continue
			}
			found, rest, err := tree.Find(words[1:])
			switch {
			case err != nil:
				t.Errorf("%s: %q: %v", event, c, err)
			case len(rest) > 0:
				t.Errorf("%s: %q: %v is not a subcommand of %q", event, c, rest, found.CommandPath())
			case answersOnlyAsAGroup(found) || !found.Runnable():
				t.Errorf("%s: %q names a group, not a command", event, c)
			}
		}
	}
}

// TestRegisteredHookCommandsRunInTheBuiltBinary runs each registered hook
// command with the binary built from this tree, the way Claude Code does: an
// event on stdin, in the project. Each exits 0; a made-up sibling fails with
// nothing on stdout.
func TestRegisteredHookCommandsRunInTheBuiltBinary(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init", "--claude"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	bin := graphlumeBinary(t)
	seen := map[string]bool{}
	for _, list := range registeredHookCommands(t, filepath.Join(root, ".claude", "settings.json")) {
		for _, c := range list {
			if seen[c] {
				continue
			}
			seen[c] = true
			words := strings.Fields(c)
			cmd := exec.Command(bin, words[1:]...) // #nosec G204 -- the binary under test
			cmd.Dir = root
			cmd.Stdin = strings.NewReader(`{"session_id":"t","hook_event_name":"SessionStart","cwd":` + jsonString(root) + `}`)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Errorf("%q: %v\n%s", c, err, stderr.String())
			}
		}
	}
	cmd := exec.Command(bin, "hook", "nosuchcmd") // #nosec G204 -- the binary under test
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err == nil {
		t.Error("hook nosuchcmd exited 0")
	}
	if stdout.Len() != 0 {
		t.Errorf("hook nosuchcmd wrote to stdout:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "unknown command") {
		t.Errorf("stderr: %s", stderr.String())
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
