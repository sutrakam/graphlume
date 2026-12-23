package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type selectJSON struct {
	MergeBase string `json:"merge_base"`
	Evidence  string `json:"evidence"`
	Selected  []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	} `json:"selected"`
	Skipped []string `json:"skipped"`
}

func (s selectJSON) reasonOf(id string) string {
	for _, x := range s.Selected {
		if x.ID == id {
			return x.Reason
		}
	}
	return ""
}

// selectProject builds a repository with a base commit holding the selection
// config and a feature commit that changes a/a.go and, as a hostile PR would,
// empties the config. It returns the root and the base commit.
func selectProject(t *testing.T) (root, base string) {
	t.Helper()
	skipWithoutGitOrSh(t)
	root = isolate(t)
	pkg := func(name string) string {
		return "package " + name + "\n\nimport \"testing\"\n\nfunc Test" + name + "(t *testing.T) {}\n"
	}
	writeFiles(t, root, map[string]string{
		"go.mod":                "module example.com/shop\n\ngo 1.22\n",
		"a/a.go":                "package a\n\nfunc A() int { return 1 }\n",
		"a/a_test.go":           pkg("a"),
		"b/b.go":                "package b\n\nfunc B() int { return 1 }\n",
		"b/b_test.go":           pkg("b"),
		"c/c.go":                "package c\n\nfunc C() int { return 1 }\n",
		"c/c_test.go":           pkg("c"),
		"e2e/e2e_test.go":       pkg("e2e"),
		".graphlume-select.yml": "always:\n  - \"e2e/**\"\n",
	})
	gitRun(t, root, "init", "-q", "-b", "main")
	gitRun(t, root, "add", "go.mod", "a", "b", "c", "e2e", ".graphlume-select.yml")
	gitRun(t, root, "commit", "-q", "-m", "base")
	base = gitRun(t, root, "rev-parse", "HEAD")
	gitRun(t, root, "checkout", "-q", "-b", "feature")
	writeFiles(t, root, map[string]string{
		"a/a.go":                "package a\n\nfunc A() int { return 2 }\n",
		".graphlume-select.yml": "always: []\n",
	})
	gitRun(t, root, "add", "a/a.go", ".graphlume-select.yml")
	gitRun(t, root, "commit", "-q", "-m", "change a, weaken the selection")
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root, base
}

func runSelect(t *testing.T, root string, args ...string) selectJSON {
	t.Helper()
	out, err := run(t, root, append([]string{"--json", "tests", "--select", "--base", "main"}, args...)...)
	if err != nil {
		t.Fatalf("tests --select: %v\n%s", err, out)
	}
	var rep selectJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	return rep
}

func writeEvidence(t *testing.T, commit string, tests map[string][]string, tamper bool) string {
	t.Helper()
	sum := selectionEvidenceDigest(commit, tests)
	if tamper {
		tests["c/c_test.go::Testc"] = []string{"a/a.go"}
	}
	b, _ := json.Marshal(map[string]any{"commit": commit, "sha256": sum, "tests": tests})
	p := filepath.Join(t.TempDir(), "evidence.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// The PR emptied always: the config at the merge base still applies.
func TestSelectionReadsMergeBaseConfig(t *testing.T) {
	parallelTest(t)
	root, base := selectProject(t)
	rep := runSelect(t, root)
	if rep.MergeBase != base {
		t.Fatalf("merge base %q, want %q", rep.MergeBase, base)
	}
	if rep.reasonOf("e2e/e2e_test.go::Teste2e") != "always" {
		t.Fatalf("the base config's always rule was not applied: %+v", rep.Selected)
	}
}

func TestUncertainTestsAlwaysSelected(t *testing.T) {
	parallelTest(t)
	root, base := selectProject(t)
	ev := writeEvidence(t, base, map[string][]string{
		"a/a_test.go::Testa": {"a/a.go"},
		"b/b_test.go::Testb": {"b/b.go"},
		// c's test is absent: nothing says what it covers.
	}, false)
	rep := runSelect(t, root, "--evidence", ev)
	if rep.Evidence != "valid" {
		t.Fatalf("evidence %q", rep.Evidence)
	}
	if rep.reasonOf("a/a_test.go::Testa") != "covers a changed file" {
		t.Fatalf("a's test not selected for its coverage: %+v", rep.Selected)
	}
	if rep.reasonOf("c/c_test.go::Testc") != "uncertain" {
		t.Fatalf("a test with no coverage evidence must be selected: %+v", rep.Selected)
	}
	if len(rep.Skipped) != 1 || rep.Skipped[0] != "b/b_test.go::Testb" {
		t.Fatalf("only b's test is provably unaffected: %v", rep.Skipped)
	}

	// Evidence that does not match its digest is not evidence: every test runs.
	bad := writeEvidence(t, base, map[string][]string{"b/b_test.go::Testb": {"b/b.go"}}, true)
	rep = runSelect(t, root, "--evidence", bad)
	if rep.Evidence == "valid" || len(rep.Skipped) != 0 {
		t.Fatalf("tampered evidence was trusted: %+v", rep)
	}
	// Evidence made for another commit is not bound to this one.
	other := writeEvidence(t, "0000000000000000000000000000000000000000", map[string][]string{"b/b_test.go::Testb": {"b/b.go"}}, false)
	if rep = runSelect(t, root, "--evidence", other); rep.Evidence == "valid" || len(rep.Skipped) != 0 {
		t.Fatalf("evidence of another commit was trusted: %+v", rep)
	}
}

// A moved source file changes the coverage of the tests that covered its old
// path: the old path must count as changed, so those tests are not skipped.
func TestSelectionRenamedFileCountsOldPath(t *testing.T) {
	parallelTest(t)
	root, base := selectProject(t)
	gitRun(t, root, "checkout", "-q", base, "--", "a/a.go") // identical content, so git sees a pure rename
	gitRun(t, root, "mv", "a/a.go", "a/z.go")
	gitRun(t, root, "commit", "-q", "-am", "move a")
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	ev := writeEvidence(t, base, map[string][]string{
		"a/a_test.go::Testa": {"a/a.go"},
		"b/b_test.go::Testb": {"b/b.go"},
		"c/c_test.go::Testc": {"c/c.go"},
	}, false)
	rep := runSelect(t, root, "--evidence", ev)
	if rep.reasonOf("a/a_test.go::Testa") != "covers a changed file" {
		t.Fatalf("a test covering the moved file's old path was not selected: %+v skipped %v", rep.Selected, rep.Skipped)
	}
}

func TestSelectionRejectsOptionLikeBase(t *testing.T) {
	parallelTest(t)
	root, _ := selectProject(t)
	if out, err := run(t, root, "tests", "--select", "--base", "--output=x"); err == nil {
		t.Fatalf("an option-like --base was accepted:\n%s", out)
	}
}
