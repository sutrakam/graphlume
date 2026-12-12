package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestIndexersListJSONIsSnakeCase: the plan in `indexers list --json` is a
// view written for the JSON contract, not the internal indexer.Plan struct:
// snake_case keys, the timeout in milliseconds, and [] for an empty list.
func TestIndexersListJSONIsSnakeCase(t *testing.T) {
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
	for _, k := range []string{"repo_root", "accuracy", "provision_policy", "runner", "timeout_ms", "projects", "toolchain", "steps", "containers", "sources", "rows"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("key %q missing\n%s", k, out)
		}
	}
	if _, ok := doc["timeout_ms"].(float64); !ok {
		t.Errorf("timeout_ms = %v, want a number", doc["timeout_ms"])
	}
	walkJSON(t, "", doc, func(path string, v any) {
		if v == nil {
			t.Errorf("%s is null\n%s", path, out)
		}
	}, func(path, key string) {
		if strings.ToLower(key) != key {
			t.Errorf("%s: key %q is not snake_case", path, key)
		}
	})
}

// walkJSON visits every value in a decoded JSON document, calling value for
// each and key for each object key.
func walkJSON(t *testing.T, path string, v any, value func(path string, v any), key func(path, key string)) {
	t.Helper()
	value(path, v)
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if key != nil {
				key(path, k)
			}
			walkJSON(t, path+"."+k, e, value, key)
		}
	case []any:
		for i, e := range x {
			walkJSON(t, fmt.Sprintf("%s[%d]", path, i), e, value, key)
		}
	}
}

func TestIndexersListRowsCarryProof(t *testing.T) {
	parallelTest(t)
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
