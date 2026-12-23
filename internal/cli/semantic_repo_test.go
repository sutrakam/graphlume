package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRepoConfigSemanticKeyWarns: a cloned repository's semantic: key is
// named on stderr as ignored, once, and the command still runs.
func TestRepoConfigSemanticKeyWarns(t *testing.T) {
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, ".graphlume.yml"), []byte("semantic:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	_, stderr, err := runHook(t, root, strings.NewReader(""), "status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if strings.Count(stderr, "semantic:") != 1 || !strings.Contains(stderr, "ignored") {
		t.Errorf("stderr = %q, want one warning that semantic: is ignored", stderr)
	}
	b, _ := os.ReadFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"))
	if strings.Contains(string(b), "semantic") {
		t.Errorf("the repository's semantic: key reached the user config:\n%s", b)
	}
}
