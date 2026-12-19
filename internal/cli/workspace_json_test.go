package cli

import (
	"strings"
	"testing"
)

// CLI end-to-end M10: workspace list --json held "schema_version" twice in
// one object, the registry's own and the output's.
func TestWorkspaceListJSONHasOneSchemaVersion(t *testing.T) {
	root := isolate(t)
	out, err := run(t, root, "workspace", "list", "--json")
	if err != nil {
		t.Fatalf("workspace list --json: %v\n%s", err, out)
	}
	// Each project carries its own schema_version; the document's top level
	// (two-space indent) must hold the key once.
	if n := strings.Count(out, "\n  \"schema_version\":"); n != 1 {
		t.Errorf("schema_version appears %d times at the top level:\n%s", n, out)
	}
	if !strings.Contains(out, `"registry_schema_version"`) {
		t.Errorf("the registry's version is missing:\n%s", out)
	}
}
