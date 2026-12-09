package cli

import (
	"bytes"
	"strings"
	"testing"
)

// runRoot executes the root command with args and returns what it printed.
func runRoot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

// TestCompletionIsCobrasOwn: cobra's built-in completion command has a
// subcommand per shell, --no-descriptions and the bash V2 script. A
// hand-written replacement lost all three, so the built-in must stay.
func TestCompletionIsCobrasOwn(t *testing.T) {
	parallelTest(t)
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		out, err := runRoot(t, "completion", shell, "--no-descriptions")
		if err != nil {
			t.Fatalf("completion %s --no-descriptions: %v", shell, err)
		}
		if !strings.Contains(out, "graphlume") {
			t.Errorf("completion %s printed no script: %.80q", shell, out)
		}
	}
	out, err := runRoot(t, "completion", "bash")
	if err != nil || !strings.Contains(out, "bash completion V2") {
		t.Errorf("completion bash is not the V2 script (err %v): %.80q", err, out)
	}
}
