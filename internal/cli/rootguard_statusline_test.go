package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// runStatuslineAsRoot runs graphlume with args under a fresh HOME, as root.
func runStatuslineAsRoot(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("SUDO_USER", "")
	root := NewRoot()
	var out bytes.Buffer
	root.SetIn(strings.NewReader("{}"))
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

// TestStatuslineInstallRefusesRoot: the bare status line writes nothing and
// stays allowed as root, but install and remove write Claude Code's settings
// file and a .graphlume.bak beside it. Run as root they would leave those
// root-owned, so they are refused unless --allow-root is given.
func TestStatuslineInstallRefusesRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no root user on Windows")
	}
	asRoot(t)
	home := t.TempDir()
	settings := filepath.Join(home, ".claude", "settings.json")

	for _, sub := range []string{"install", "remove"} {
		if _, err := runStatuslineAsRoot(t, home, "statusline", sub); err == nil || !strings.Contains(err.Error(), "--allow-root") {
			t.Fatalf("statusline %s as root: want the --allow-root refusal, got %v", sub, err)
		}
		if _, err := os.Stat(settings); !os.IsNotExist(err) {
			t.Fatalf("statusline %s as root wrote %s: %v", sub, settings, err)
		}
	}

	if _, err := runStatuslineAsRoot(t, home, "statusline"); err != nil {
		t.Fatalf("the bare status line writes nothing and must run as root: %v", err)
	}

	if _, err := runStatuslineAsRoot(t, home, "--allow-root", "statusline", "install"); err != nil {
		t.Fatalf("statusline install --allow-root: %v", err)
	}
	if _, err := os.Stat(settings); err != nil {
		t.Fatalf("statusline install --allow-root wrote nothing: %v", err)
	}
}
