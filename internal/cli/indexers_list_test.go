package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/registry"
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
	var cov []registry.CheckedFile
	for i := range 10 {
		cov = append(cov, registry.CheckedFile{Path: fmt.Sprintf("web/src/f%d.ts", i), Language: "typescript", Checked: i < 4})
	}
	rows := listRows(plan, cov)
	if len(rows) != 1 || rows[0].Files != 10 || rows[0].ProofPct == nil || *rows[0].ProofPct != 40 {
		t.Fatalf("rows = %+v", rows)
	}
	rows = listRows(plan, nil)
	if rows[0].ProofPct != nil {
		t.Fatal("proof shown with no index")
	}
}

// A row's files and proof are its own project's: not the language's across the
// repository, not a deeper project's of that language, and not those of a
// directory whose name only starts the same.
func TestIndexersListCountsEachProjectsOwnFiles(t *testing.T) {
	parallelTest(t)
	step := func(l indexer.Language, dir string) indexer.Step {
		return indexer.Step{Project: indexer.Project{Language: l, Dir: dir}}
	}
	plan := indexer.Plan{Steps: []indexer.Step{
		step(indexer.LangPython, "."), step(indexer.LangPython, "svc"), step(indexer.LangTypeScript, "web"),
		step(indexer.LangTypeScript, "web/admin"), step(indexer.LangTypeScript, "empty"),
	}}
	rows := listRows(plan, []registry.CheckedFile{
		{Path: "setup.py", Language: "python"},
		{Path: "svc/a.py", Language: "python", Checked: true},
		{Path: "svc/deep/er/b.py", Language: "python", Checked: true},
		{Path: "svc2/c.py", Language: "python"},
		{Path: "web/index.ts", Language: "typescript", Checked: true},
		{Path: "web/util.ts", Language: "typescript"},
		{Path: "web/admin/src/a.ts", Language: "typescript"},
		{Path: "website/x.ts", Language: "typescript", Checked: true},
	})
	want := []struct {
		files, checked int64
		pct            float64
	}{{2, 0, 0}, {2, 2, 100}, {2, 1, 50}, {1, 0, 0}, {0, 0, -1}}
	for i, w := range want {
		r, pct := rows[i], -1.0
		if r.ProofPct != nil {
			pct = *r.ProofPct
		}
		if r.Files != w.files || r.Checked != w.checked || pct != w.pct {
			t.Errorf("%s at %s: files=%d checked=%d proof=%v, want %+v", r.Language, r.Dir, r.Files, r.Checked, pct, w)
		}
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
