package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupRegistersTheProject(t *testing.T) {
	root := isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	if out, err := run(t, root, "setup", "--local", "--no-rules", "--no-index"); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(home, ".graphlume", "registry.json"))
	if err != nil {
		t.Fatalf("no registry after setup: %v", err)
	}
	if !strings.Contains(string(b), filepath.Base(root)) {
		t.Fatalf("registry does not list the project:\n%s", b)
	}
}
