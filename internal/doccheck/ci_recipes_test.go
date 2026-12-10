package doccheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestCIRecipesCoverGatingCommands holds each CI guide to the three commands a
// pipeline runs (index, verify, pr-impact) and to the exit-code gating that
// decides whether the job fails.
func TestCIRecipesCoverGatingCommands(t *testing.T) {
	repo := filepath.Join("..", "..")
	for _, name := range []string{"gitlab", "jenkins", "azure"} {
		raw, err := os.ReadFile(filepath.Join(repo, "docs", "guides", "ci", name+".md"))
		if err != nil {
			t.Errorf("%s guide: %v", name, err)
			continue
		}
		doc := string(raw)
		for _, want := range []string{"graphlume index", "graphlume --json verify", "pr-impact", "exit code"} {
			if !strings.Contains(doc, want) {
				t.Errorf("docs/guides/ci/%s.md does not mention %q", name, want)
			}
		}
	}
}

// TestCIExamplesAreValidYAML parses every YAML example under examples/ci and
// requires at least one, so a broken pipeline file fails the suite rather than
// the first pipeline run that copies it.
func TestCIExamplesAreValidYAML(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "ci")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		ext := filepath.Ext(e.Name())
		if e.IsDir() || (ext != ".yml" && ext != ".yaml") {
			continue
		}
		n++
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Errorf("examples/ci/%s: %v", e.Name(), err)
		} else if v == nil {
			t.Errorf("examples/ci/%s: empty document", e.Name())
		}
	}
	if n == 0 {
		t.Fatal("examples/ci has no YAML examples")
	}
}
