package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// W-15: `ui projects` printed LANGS — for an indexed Java repository, because
// nothing wrote the registry entry's languages.
func TestUIProjectsListsTheIndexedLanguages(t *testing.T) {
	root := isolate(t)
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "A.java"),
		[]byte("package a;\n\npublic class A {\n    void run() {}\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, t.TempDir(), "ui", "projects", "--json")
	if err != nil {
		t.Fatalf("ui projects: %v\n%s", err, out)
	}
	var doc struct {
		Projects []struct {
			Path      string   `json:"path"`
			Languages []string `json:"languages"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	want := multirepo.CanonicalPath(root)
	for _, p := range doc.Projects {
		if multirepo.CanonicalPath(p.Path) == want {
			if !slices.Contains(p.Languages, "java") {
				t.Errorf("languages = %v, want java", p.Languages)
			}
			return
		}
	}
	t.Fatalf("%s is not listed:\n%s", root, out)
}
