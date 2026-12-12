package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInitClaudePersonalWritesSettingsLocal (audit 12): `init --claude
// --personal` registers the hooks in .claude/settings.local.json, the file
// Claude Code keeps out of the repository, with what --claude writes into
// .claude/settings.json; .claude/settings.json is not touched. clean takes the
// hooks out again.
func TestInitClaudePersonalWritesSettingsLocal(t *testing.T) {
	home := isolateHome(t)
	shared := isolate(t)
	if out, err := run(t, shared, "init", "--claude"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := readText(t, filepath.Join(shared, ".claude", "settings.json"))

	root := isolate(t)
	own := "{\n  \"model\": \"opus\"\n}\n"
	writeFiles(t, root, map[string]string{".claude/settings.json": own})
	out, err := run(t, root, "init", "--claude", "--personal")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := readText(t, filepath.Join(root, ".claude", "settings.local.json")); got != want {
		t.Errorf("settings.local.json:\n%s\nwant:\n%s", got, want)
	}
	if got := readText(t, filepath.Join(root, ".claude", "settings.json")); got != own {
		t.Errorf("settings.json was changed:\n%s", got)
	}
	if !strings.Contains(out, "settings.local.json") {
		t.Errorf("the output does not name settings.local.json:\n%s", out)
	}
	if out, err := run(t, root, "init", "--claude", "--personal"); err != nil || !strings.Contains(out, "already set up") {
		t.Errorf("second run: %v\n%s", err, out)
	}
	if _, err := cleanAgentConfigs(home, root, false); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(root, ".claude", "settings.local.json")); strings.Contains(got, "graphlume") {
		t.Errorf("clean left the hooks in settings.local.json:\n%s", got)
	}
}

// TestPersonalNeedsClaude: --personal only chooses where --claude writes.
func TestPersonalNeedsClaude(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if _, err := run(t, root, "init", "--personal"); err == nil {
		t.Error("--personal without --claude was accepted")
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); err == nil {
		t.Error(".claude was written")
	}
}

// TestInitClaudePersonalDryRunNamesSettingsLocal: the plan names the file.
func TestInitClaudePersonalDryRunNamesSettingsLocal(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	out, err := run(t, root, "init", "--claude", "--personal", "--dry-run")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, filepath.Join(".claude", "settings.local.json")) {
		t.Errorf("dry run:\n%s", out)
	}
}
