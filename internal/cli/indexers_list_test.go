package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func TestIndexersListJSONKeepsThePlanAndAddsRows(t *testing.T) {
	root := isolate(t)
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/x\n"), 0o600)
	out, err := run(t, root, "--json", "indexers", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	for _, k := range []string{"RepoRoot", "Steps", "rows"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("key %q missing: existing consumers or the new rows lost", k)
		}
	}
}

func TestIndexersListRowsCarryProof(t *testing.T) {
	plan := indexer.Plan{Steps: []indexer.Step{{Project: indexer.Project{Language: indexer.LangTypeScript, Dir: "web"}, Indexer: indexer.SCIPTypeScript}}}
	rows := listRows(plan, []registry.CheckedLanguage{{Language: "typescript", Files: 10, Checked: 4}})
	if len(rows) != 1 || rows[0].Files != 10 || rows[0].ProofPct == nil || *rows[0].ProofPct != 40 {
		t.Fatalf("rows = %+v", rows)
	}
	rows = listRows(plan, nil)
	if rows[0].ProofPct != nil {
		t.Fatal("proof shown with no index")
	}
}

func TestIndexersListStrictFailsWhenAnythingIsNotReady(t *testing.T) {
	root := isolate(t)
	_ = os.WriteFile(filepath.Join(root, "pom.xml"), []byte("<project/>"), 0o600)
	out, err := run(t, root, "indexers", "list", "--strict")
	if !strings.Contains(out, "java") {
		t.Skipf("no java project detected:\n%s", out)
	}
	var ec *ExitCodeError
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("err = %v, want exit 1 for a blocked step\n%s", err, out)
	}
}
