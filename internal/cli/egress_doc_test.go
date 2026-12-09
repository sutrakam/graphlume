package cli

import (
	"strings"
	"testing"
)

// Every way GraphLume reaches the network is in one table, with what starts
// it and what forbids it. A new path that is not added here fails this test
// only if someone adds it to this list; the zero-egress gate (scripts/
// verify-zero-egress.sh) is what catches a path nobody listed.
func TestEgressInventoryNamesEveryNetworkPath(t *testing.T) {
	parallelTest(t)
	doc := repoFile(t, "docs/operations/egress.md")
	for _, want := range []string{
		"graphlume indexers install", "graphlume semantic enable", "graphlume index pull", "graphlume scip pull",
		"npm", "go install", "docker pull", "dotnet tool", "Maven", "Gradle",
		"graphlume serve --http", "--allow-remote", "OTLP", "-tags otel",
		"install.sh", "GRAPHLUME_OFFLINE", "allow_network_downloads", "~/.graphlume/network.jsonl",
		"scripts/verify-zero-egress.sh", "OAuth",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("docs/operations/egress.md does not mention %q", want)
		}
	}
	sec := repoFile(t, ".github/SECURITY.md")
	if strings.Contains(sec, "one command that reaches the network") {
		t.Error(".github/SECURITY.md still claims one command reaches the network")
	}
	if !strings.Contains(sec, "docs/operations/egress.md") {
		t.Error(".github/SECURITY.md does not link the egress inventory")
	}
	if !strings.Contains(repoFile(t, "README.md"), "docs/operations/egress.md") {
		t.Error("README.md does not link the egress inventory")
	}
}
