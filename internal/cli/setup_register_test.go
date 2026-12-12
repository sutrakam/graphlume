package cli

import (
	"os"
	"path/filepath"
	"runtime"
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

// An agent config setup cannot write fails setup: the error was dropped and
// setup exited 0, saying GraphLume was ready.
func TestSetupFailsWhenAnAgentConfigCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory its owner cannot write to")
	}
	root := isolate(t)
	t.Setenv("HOME", t.TempDir())
	cursor := filepath.Join(root, ".cursor")
	if err := os.Mkdir(cursor, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cursor, 0o700) })
	out, err := run(t, root, "setup", "--local", "--no-rules", "--no-index")
	if err == nil || !strings.Contains(err.Error(), "register the MCP server") {
		t.Fatalf("setup = %v, want a failure naming the agent step\n%s", err, out)
	}
	if strings.Contains(out, "GraphLume is ready") {
		t.Errorf("a failed setup says it is ready:\n%s", out)
	}
}

// --hook chooses how the hook --claude registers runs; without --claude it is
// refused rather than ignored.
func TestInitRefusesHookWithoutClaude(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "init", "--hook", "mcp"); err == nil || !strings.Contains(err.Error(), "--hook needs --claude") {
		t.Fatalf("init --hook without --claude = %v\n%s", err, out)
	}
}
