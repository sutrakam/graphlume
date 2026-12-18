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
	if n := strings.Count(out, `"schema_version"`); n != 1 {
		t.Errorf("schema_version appears %d times:\n%s", n, out)
	}
	if !strings.Contains(out, `"registry_schema_version"`) {
		t.Errorf("the registry's version is missing:\n%s", out)
	}
}
