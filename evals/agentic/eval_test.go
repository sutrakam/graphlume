package agentic

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var runFields = []string{"question_id", "mode", "f1", "input_tokens", "context_tokens_after", "wall_ms", "first_tool_graphlume"}
var topFields = []string{"date", "agent", "dry_run", "runs"}
var secretRe = regexp.MustCompile(`(?i)sk-[a-z0-9_-]{8,}|bearer\s+\S+|api[_-]?key|secret|password|ghp_[A-Za-z0-9]+`)

func readIn(t *testing.T, dir, name string) []byte {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func checkResults(t *testing.T, label string, raw []byte) {
	t.Helper()
	if m := secretRe.Find(raw); m != nil {
		t.Errorf("%s: secret-like text %q", label, m)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	for k := range top {
		if !contains(topFields, k) {
			t.Errorf("%s: unexpected top-level key %q", label, k)
		}
	}
	var runs []map[string]any
	if err := json.Unmarshal(top["runs"], &runs); err != nil || len(runs) == 0 {
		t.Fatalf("%s: runs missing or empty: %v", label, err)
	}
	for _, r := range runs {
		for k := range r {
			if !contains(runFields, k) {
				t.Errorf("%s: unexpected run key %q", label, k)
			}
		}
		for _, k := range runFields {
			if _, ok := r[k]; !ok {
				t.Errorf("%s: run missing %q", label, k)
			}
		}
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestEvalResultsSchema(t *testing.T) {
	// Every recorded results file.
	files, _ := filepath.Glob("results/*.json")
	for _, f := range files {
		checkResults(t, f, readIn(t, "results", filepath.Base(f)))
	}
	// A dry run with the fake agent produces a conforming file.
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not found")
	}
	out := t.TempDir()
	cmd := exec.Command("python3", "-I", "run.py", "--dry-run", "--out-dir", out, "--date", "2000-01-01")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dry run: %v\n%s", err, b)
	}
	raw := readIn(t, out, "2000-01-01.json")
	checkResults(t, "dry run", raw)
	var res struct {
		Runs []struct {
			Mode string  `json:"mode"`
			F1   float64 `json:"f1"`
			GL   bool    `json:"first_tool_graphlume"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	for _, r := range res.Runs {
		if (r.Mode == "with") != (r.F1 == 1 && r.GL) {
			t.Errorf("fake agent: mode %s f1 %v first_tool_graphlume %v", r.Mode, r.F1, r.GL)
		}
	}
	if strings.Count(string(raw), `"with"`) != strings.Count(string(raw), `"without"`) {
		t.Error("with/without runs unbalanced")
	}
	// Every question has a non-empty answer key.
	var qs []struct {
		ID  string   `json:"id"`
		Key []string `json:"answer_key"`
	}
	if err := json.Unmarshal(readIn(t, ".", "questions.json"), &qs); err != nil || len(qs) == 0 {
		t.Fatalf("questions: %v", err)
	}
	for _, q := range qs {
		if q.ID == "" || len(q.Key) == 0 {
			t.Errorf("question %q has no answer key", q.ID)
		}
	}
}
