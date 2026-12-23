package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInitAllJSONDoesTheWholeOnboarding(t *testing.T) {
	root := isolate(t)
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { helper() }\n\nfunc helper() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "--json", "init", "--all", "--no-semantic", "--local")
	if err != nil {
		t.Fatalf("init --all --json: %v\n%s", err, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output is not one JSON document: %v\n%s", err, out)
	}
	for _, k := range []string{"project", "index_path", "indexed", "agents", "rules"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("JSON lacks %q: %s", k, out)
		}
	}
	if doc["indexed"] != true {
		t.Errorf("indexed = %v, want true", doc["indexed"])
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); err == nil {
		t.Errorf("--all --json created AGENTS.md without --agents-md")
	}
	if doc["agents_md"] != agentsMDSkipped {
		t.Errorf("agents_md = %v, want the opt-in note %q", doc["agents_md"], agentsMDSkipped)
	}
}
