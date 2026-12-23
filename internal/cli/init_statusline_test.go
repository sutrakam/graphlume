package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initAllRoot(t *testing.T) (root, home string) {
	t.Helper()
	root = isolate(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, ideHome(t, root, []string{"Claude Code"})
}

func TestInitInstallsStatuslineWhenFree(t *testing.T) {
	root, home := initAllRoot(t)
	out, err := run(t, root, "init", "--all", "--no-semantic")
	if err != nil {
		t.Fatalf("init --all: %v\n%s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil || !strings.Contains(string(got), "statusLine") {
		t.Fatalf("no status line in the user settings (err=%v):\n%s", err, got)
	}
}

func TestInitNoStatuslineLeavesSettingsAlone(t *testing.T) {
	root, home := initAllRoot(t)
	if out, err := run(t, root, "init", "--all", "--no-semantic", "--no-statusline"); err != nil {
		t.Fatalf("init --all: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Error("--no-statusline still wrote the settings")
	}
}

func TestInitLeavesOtherStatuslineAlone(t *testing.T) {
	root, home := initAllRoot(t)
	// the project's own settings hold another status line
	other := `{"statusLine":{"type":"command","command":"my-line"}}`
	p := filepath.Join(root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "init", "--all", "--no-semantic")
	if err != nil {
		t.Fatalf("init --all: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(p); string(b) != other {
		t.Errorf("the other status line was changed:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Error("a user-level status line was added beside the other one")
	}
	if !strings.Contains(out, "statusline install --replace") {
		t.Errorf("the command to switch was not printed:\n%s", out)
	}
}
