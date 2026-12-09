package cli

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The DCO check reads a pull request's commits through the API and checks
// out nothing, so a fork's code never runs with the repository's token. It
// needs read access only.
func TestDCOWorkflowRunsNoPullRequestCode(t *testing.T) {
	parallelTest(t)
	raw := repoFile(t, ".github/workflows/dco.yml")
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if got := workflowTriggers(mapValue(doc.Content[0], "on")); len(got) != 1 || got[0] != "pull_request" {
		t.Errorf("dco.yml triggers = %v, want [pull_request]", got)
	}
	if strings.Contains(raw, "actions/checkout") {
		t.Error("dco.yml checks out code; it must only read commit metadata")
	}
	for _, want := range []string{"contents: read", "pull-requests: read", "Signed-off-by: $name <$email>", "git commit -s"} {
		if !strings.Contains(raw, want) {
			t.Errorf("dco.yml lacks %q", want)
		}
	}
	c := repoFile(t, ".github/CONTRIBUTING.md")
	for _, want := range []string{"Developer Certificate of Origin", "git commit -s", "https://developercertificate.org"} {
		if !strings.Contains(c, want) {
			t.Errorf("CONTRIBUTING.md lacks %q", want)
		}
	}
}
