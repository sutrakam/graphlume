package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Uninstalling leaves no status line that runs a command which is gone, and
// leaves one GraphLume did not write.
func TestCleanAgentsTakesOutTheStatusLine(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	ours := "{\n  \"a\": 1,\n  \"statusLine\": {\"type\": \"command\", \"command\": \"graphlume statusline\"}\n}\n"
	theirs := "{\"statusLine\": {\"type\": \"command\", \"command\": \"mine.sh\"}}\n"
	user, local := filepath.Join(home, ".claude", "settings.json"), filepath.Join(root, ".claude", "settings.local.json")
	project := filepath.Join(root, ".claude", "settings.json")
	for path, text := range map[string]string{user: ours, local: ours, project: theirs} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dryRun := range []bool{true, false} {
		actions, err := cleanAgentConfigs(home, root, dryRun)
		if err != nil {
			t.Fatal(err)
		}
		said := strings.Join(actions, "\n")
		if !strings.Contains(said, user) || !strings.Contains(said, local) || strings.Contains(said, project) {
			t.Errorf("dry run %v: %s", dryRun, said)
		}
		for path, text := range map[string]string{user: ours, local: ours, project: theirs} {
			want := text
			if !dryRun && path != project {
				want = "{\n  \"a\": 1\n}\n"
			}
			if got := readText(t, path); got != want {
				t.Errorf("dry run %v: %s = %q, want %q", dryRun, path, got, want)
			}
		}
	}
	// A settings file that cannot be read as JSON does not stop the rest.
	if err := os.WriteFile(user, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanAgentConfigs(home, root, false); err != nil {
		t.Errorf("an unreadable settings file stopped the clean: %v", err)
	}
}
