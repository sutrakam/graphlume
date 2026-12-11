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

// TestCIExamplesInstallAndAlwaysComputeVerdict holds each example pipeline to
// what a copy of it needs on a stock image: it installs a pinned GraphLume
// release, and it catches verify's exit code so pr-impact still runs and the
// verdict is written when verify finds a fact or verifies nothing.
func TestCIExamplesInstallAndAlwaysComputeVerdict(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "ci")
	for _, name := range []string{"gitlab-ci.yml", "azure-pipelines.yml", "Jenkinsfile"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("examples/ci/%s: %v", name, err)
			continue
		}
		doc := string(raw)
		for _, want := range []string{"install.sh", "--version", "graphlume init", "verify.json || rc=$?", "graphlume pr-impact", `exit "$rc"`} {
			if !strings.Contains(doc, want) {
				t.Errorf("examples/ci/%s does not contain %q", name, want)
			}
		}
	}
	jenkins, err := os.ReadFile(filepath.Join(dir, "Jenkinsfile"))
	if err == nil && !strings.Contains(string(jenkins), "git fetch") {
		t.Error("examples/ci/Jenkinsfile does not fetch the base branch the guide says it needs")
	}
	azure, err := os.ReadFile(filepath.Join(dir, "azure-pipelines.yml"))
	if err == nil && !strings.Contains(string(azure), ".graphlume") {
		t.Error("examples/ci/azure-pipelines.yml does not cache the .graphlume index the guide says to cache")
	}
}

// TestCIGuidesAreLinkedFromUserDocs keeps the CI guides findable: the user
// guide and the CLI reference link each of them.
func TestCIGuidesAreLinkedFromUserDocs(t *testing.T) {
	repo := filepath.Join("..", "..")
	for _, doc := range []string{"docs/USER_GUIDE.md", "docs/CLI.md"} {
		raw, err := os.ReadFile(filepath.Join(repo, doc))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"gitlab", "jenkins", "azure"} {
			if !strings.Contains(string(raw), "guides/ci/"+name+".md") {
				t.Errorf("%s does not link docs/guides/ci/%s.md", doc, name)
			}
		}
	}
}
