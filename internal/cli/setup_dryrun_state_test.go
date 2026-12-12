package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestSetupDryRunReportsTheRealState: on a project already set up, the dry
// run names the index's real schema version and does not say it would add
// guidance that is already there.
func TestSetupDryRunReportsTheRealState(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if out, err := run(t, root, "setup", "--no-index", "--agents-md"); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	latest, err := store.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "setup", "--dry-run", "--agents-md")
	if err != nil {
		t.Fatalf("setup --dry-run: %v\n%s", err, out)
	}
	if strings.Contains(out, "schema v0") || strings.Contains(out, "Would initialize") {
		t.Errorf("the dry run does not see the existing index:\n%s", out)
	}
	if strings.Contains(out, "Would inject") {
		t.Errorf("the dry run would inject guidance that is already present:\n%s", out)
	}
	if !strings.Contains(out, "guidance already present in AGENTS.md") {
		t.Errorf("the dry run does not say the guidance is present:\n%s", out)
	}

	out, err = run(t, root, "--json", "setup", "--dry-run", "--agents-md")
	if err != nil {
		t.Fatalf("setup --dry-run --json: %v\n%s", err, out)
	}
	var doc struct {
		SchemaVersion int  `json:"index_schema_version"`
		RulesInjected bool `json:"rules_injected"`
	}
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if doc.SchemaVersion != latest || doc.RulesInjected {
		t.Errorf("schema_version %d (want %d), rules_injected %v (want false)", doc.SchemaVersion, latest, doc.RulesInjected)
	}
}
