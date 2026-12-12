package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A syntactically broken config must not take away the commands that
// diagnose it: status and policy explain run on the defaults with a warning,
// doctor names the file as a failed check, and every other command refuses.
func TestBrokenConfigLeavesTheDiagnosticCommands(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, ".graphlume.yml"), []byte("prompt_grounding: [bad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status"}, {"policy", "explain"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Errorf("%v with a broken config: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "doctor")
	if err == nil || !strings.Contains(out, "configuration") {
		t.Errorf("doctor must fail on the configuration and name it: err=%v\n%s", err, out)
	}
	if _, err := run(t, root, "index"); err == nil {
		t.Error("index ran on a configuration it could not read")
	}
}
