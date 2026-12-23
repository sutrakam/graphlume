package cli

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// planFixture lays out a small mixed-language repository with one excluded
// tree, and returns its root.
func planFixture(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	files := map[string]string{
		"go.mod":                 "module example.com/x\n\ngo 1.22\n",
		"main.go":                "package main\n\nfunc main() {}\n",
		"util/a.go":              "package util\n\nfunc A() {}\n",
		"util/b.go":              "package util\n\nfunc B() {}\n",
		"scripts/tool.py":        "def tool():\n    pass\n",
		"scripts/other.py":       "def other():\n    pass\n",
		"node_modules/dep/i.js":  "module.exports = 1\n",
		"node_modules/dep/j.js":  "module.exports = 2\n",
		"node_modules/dep2/k.js": "module.exports = 3\n",
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// treeState is every path under root with its size and modification time.
func treeState(t *testing.T, root string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		got[p] = info.ModTime().String() + "/" + strconv.FormatInt(info.Size(), 10)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

type planDoc struct {
	Files     int `json:"files"`
	Languages []struct {
		Language string `json:"language"`
		Files    int    `json:"files"`
		Proof    string `json:"proof"`
		Indexer  string `json:"indexer"`
		Status   string `json:"status"`
	} `json:"languages"`
	Excluded []struct {
		Path  string `json:"path"`
		Files int    `json:"files"`
	} `json:"excluded"`
	Estimate struct {
		Seconds     float64 `json:"seconds"`
		MemoryBytes int64   `json:"memory_bytes"`
		IndexBytes  int64   `json:"index_bytes"`
		Basis       string  `json:"basis"`
	} `json:"estimate"`
}

// TestIndexPlanWritesNothing: `index --plan` and `init --plan` walk and
// report; they create no .graphlume directory, no index and no file.
func TestIndexPlanWritesNothing(t *testing.T) {
	parallelTest(t)
	for _, cmd := range []string{"index", "init"} {
		t.Run(cmd, func(t *testing.T) {
			root := planFixture(t)
			before := treeState(t, root)
			out, err := run(t, root, "--json", cmd, "--plan")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			var doc planDoc
			if err := json.Unmarshal([]byte(out), &doc); err != nil {
				t.Fatalf("not JSON: %v\n%s", err, out)
			}
			if doc.Files == 0 {
				t.Fatalf("plan counted no files\n%s", out)
			}
			after := treeState(t, root)
			if len(after) != len(before) {
				t.Fatalf("tree changed: %d paths before, %d after", len(before), len(after))
			}
			for p, s := range after {
				if before[p] != s {
					t.Errorf("%s changed or is new", p)
				}
			}
			if _, err := os.Stat(filepath.Join(root, ".graphlume")); err == nil {
				t.Error(".graphlume was created")
			}
		})
	}
}

// TestIndexPlanCounts: per-language counts, the indexer verdict, the excluded
// tree with its file count, and an estimate with a stated basis.
func TestIndexPlanCounts(t *testing.T) {
	parallelTest(t)
	root := planFixture(t)
	out, err := run(t, root, "--json", "index", "--plan")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc planDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	counts := map[string]int{}
	for _, l := range doc.Languages {
		counts[l.Language] = l.Files
		if l.Language == "go" && (l.Proof != "exact" || l.Indexer == "") {
			t.Errorf("go row = %+v, want exact proof with an indexer", l)
		}
		if l.Language == "python" && l.Proof == "" {
			t.Errorf("python row has no proof tier: %+v", l)
		}
	}
	if counts["go"] != 3 || counts["python"] != 2 {
		t.Errorf("counts = %v, want go 3 and python 2\n%s", counts, out)
	}
	if counts["javascript"] != 0 {
		t.Errorf("excluded node_modules was counted: %v", counts)
	}
	found := false
	for _, e := range doc.Excluded {
		if e.Path == "node_modules" && e.Files == 3 {
			found = true
		}
	}
	if !found {
		t.Errorf("excluded = %+v, want node_modules with 3 files", doc.Excluded)
	}
	if doc.Estimate.Seconds <= 0 || doc.Estimate.MemoryBytes <= 0 || doc.Estimate.IndexBytes <= 0 || doc.Estimate.Basis == "" {
		t.Errorf("estimate = %+v", doc.Estimate)
	}

	text, err := run(t, root, "index", "--plan")
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	for _, want := range []string{"go", "python", "node_modules", "Estimate"} {
		if !strings.Contains(text, want) {
			t.Errorf("text plan lacks %q:\n%s", want, text)
		}
	}
}

// TestIndexPlanGoProofNeedsNoScipGo: Go is proved by the built-in go/types
// pass, so the plan says exact whether or not scip-go is installed.
func TestIndexPlanGoProofNeedsNoScipGo(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go toolchain on PATH")
	}
	t.Setenv("PATH", filepath.Dir(goBin))
	root := planFixture(t)
	out, err := run(t, root, "--json", "index", "--plan")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc planDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	for _, l := range doc.Languages {
		if l.Language == "go" && l.Proof != "exact" {
			t.Errorf("go row = %+v, want exact proof without scip-go", l)
		}
	}
}
