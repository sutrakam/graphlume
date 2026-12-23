package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The diff checks end to end: a committed git repository, indexed and
// resolved with the Go type checker (so its calls are `exact`), an edit in
// the working tree, and `verify` with no flags, as an agent runs it.

const (
	verifyStoreGo = "package m\n\nfunc Save(id string) error { return nil }\n\nfunc Load(id string) string { return id }\n"
	verifyServeGo = "package m\n\nfunc Place(id string) error { return Save(id) }\n"
	verifyServeT  = "package m\n\nimport \"testing\"\n\nfunc TestPlace(t *testing.T) { _ = Place(\"x\") }\n"
	verifyStoreT  = "package m\n\nimport \"testing\"\n\nfunc TestLoad(t *testing.T) { _ = Load(\"x\") }\n"
)

// verifyGitRepo commits a small Go module, indexes and resolves it.
func verifyGitRepo(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	gitRepo(t, root, map[string]string{
		"go.mod":          "module example.com/m\n\ngo 1.22\n",
		"store.go":        verifyStoreGo,
		"service.go":      verifyServeGo,
		"service_test.go": verifyServeT,
		"store_test.go":   verifyStoreT,
	})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

type verifyJSON struct {
	Disposition string `json:"disposition"`
	Findings    []struct {
		Kind       string `json:"kind"`
		Path       string `json:"path"`
		Symbol     string `json:"symbol"`
		Standing   string `json:"standing"`
		Confidence string `json:"confidence"`
		Summary    string `json:"summary"`
		Evidence   string `json:"evidence"`
	} `json:"findings"`
	Unknowns []string `json:"unknowns"`
}

// runVerifyJSON runs verify --json and returns the report and the exit code.
func runVerifyJSON(t *testing.T, root string, args ...string) (verifyJSON, int, string) {
	t.Helper()
	// stdout only: a deprecated alias such as --fail-on-leads prints its
	// notice on stderr, and the report is what stdout holds.
	out, _, err := runSplit(t, root, append([]string{"verify", "--json"}, args...)...)
	var rep verifyJSON
	if jerr := json.Unmarshal([]byte(out), &rep); jerr != nil {
		t.Fatalf("verify --json did not emit a report (%v): %v\n%s", err, jerr, out)
	}
	return rep, exitCodeOf(err), out
}

func (r verifyJSON) has(kind, path, symbol string) bool {
	for _, f := range r.Findings {
		if f.Kind == kind && f.Path == path && (symbol == "" || f.Symbol == symbol) {
			return true
		}
	}
	return false
}

func (r verifyJSON) count(kind string) int {
	n := 0
	for _, f := range r.Findings {
		if f.Kind == kind {
			n++
		}
	}
	return n
}

// TestVerifyCatchesBrokenExactCaller: Save gains a parameter and Place, in
// a file the change left alone, still calls it with one. The type checker
// proved that call, so the finding is a fact and verify exits 1. When the
// caller's file changes too, it is not reported: it may have been updated.
func TestVerifyCatchesBrokenExactCaller(t *testing.T) {
	parallelTest(t)
	root := verifyGitRepo(t)
	writeFiles(t, root, map[string]string{
		"store.go": "package m\n\nfunc Save(id string, n int) error { return nil }\n\nfunc Load(id string) string { return id }\n",
	})

	rep, code, out := runVerifyJSON(t, root)
	if code != 1 || rep.Disposition != "fail" {
		t.Fatalf("exit %d, disposition %q; want 1 and fail for a broken exact caller\n%s", code, rep.Disposition, out)
	}
	var found bool
	for _, f := range rep.Findings {
		if f.Kind == "broken_caller" && f.Path == "service.go" && f.Symbol == "Place" {
			found = true
			if f.Standing != "fact" || f.Confidence != "exact" {
				t.Errorf("broken caller standing %q confidence %q, want fact on exact", f.Standing, f.Confidence)
			}
			if !strings.Contains(f.Evidence, "service.go:3") || !strings.Contains(f.Evidence, "parameter count changed from 1 to 2") {
				t.Errorf("evidence does not cite the call site and the change: %q", f.Evidence)
			}
		}
	}
	if !found {
		t.Fatalf("Place calling the changed Save was not reported:\n%s", out)
	}

	// The caller's file is in the change: no broken-caller finding.
	writeFiles(t, root, map[string]string{
		"service.go": "package m\n\nfunc Place(id string) error { return Save(id, 1) }\n",
	})
	rep, _, out = runVerifyJSON(t, root)
	if n := rep.count("broken_caller"); n != 0 {
		t.Fatalf("a caller in a changed file was reported as broken (%d):\n%s", n, out)
	}
}

// TestVerifyCatchesUnreachedTest: Save's body changes and TestLoad is
// edited. TestLoad reaches only Load, which did not change, so it is an
// edited test reaching no changed definition. TestPlace, edited too, still
// calls Place, which calls Save: it reaches the change and is not reported.
// Save stays covered by that test, and Load is unchanged, so nothing is
// reported as untested.
func TestVerifyCatchesUnreachedTest(t *testing.T) {
	parallelTest(t)
	root := verifyGitRepo(t)
	writeFiles(t, root, map[string]string{
		"store.go":        "package m\n\nfunc Save(id string) error {\n\tif id == \"\" {\n\t\treturn nil\n\t}\n\treturn nil\n}\n\nfunc Load(id string) string { return id }\n",
		"store_test.go":   "package m\n\nimport \"testing\"\n\nfunc TestLoad(t *testing.T) { _ = Load(\"y\") }\n",
		"service_test.go": "package m\n\nimport \"testing\"\n\nfunc TestPlace(t *testing.T) { _ = Place(\"y\") }\n",
	})

	rep, code, out := runVerifyJSON(t, root)
	if !rep.has("unreached_test", "store_test.go", "TestLoad") {
		t.Fatalf("TestLoad, edited and reaching no changed definition, was not reported:\n%s", out)
	}
	if rep.has("unreached_test", "service_test.go", "TestPlace") {
		t.Errorf("TestPlace reaches Save through Place and was reported as unreached:\n%s", out)
	}
	if n := rep.count("untested_change"); n != 0 {
		t.Errorf("Save is covered by TestPlace, yet %d definition(s) were reported untested:\n%s", n, out)
	}
	for _, f := range rep.Findings {
		if f.Kind == "unreached_test" && f.Standing != "lead" {
			t.Errorf("test reach is never a proof; finding standing %q", f.Standing)
		}
	}
	if code != 0 {
		t.Errorf("exit %d, want 0: test-reach findings are leads\n%s", code, out)
	}

	// A test edited so it no longer calls anything that reaches Save leaves
	// Save untested: the index's claim was about the test before the edit.
	writeFiles(t, root, map[string]string{
		"service_test.go": "package m\n\nimport \"testing\"\n\nfunc TestPlace(t *testing.T) {}\n",
	})
	rep, _, out = runVerifyJSON(t, root)
	if !rep.has("untested_change", "store.go", "Save") {
		t.Errorf("Save lost its only test in this change and was not reported untested:\n%s", out)
	}
}

// TestVerifyDetectsNewDBWriteAndConfigKey: the change makes a function
// write a table it did not write before, read an environment variable it
// did not read, and adds a key to a YAML file. Each is reported by name,
// and no configuration value appears anywhere in the report.
func TestVerifyDetectsNewDBWriteAndConfigKey(t *testing.T) {
	parallelTest(t)
	root := verifyGitRepo(t)
	gitCommitAll(t, root, map[string]string{
		"refund.go":      "package m\n\nimport \"database/sql\"\n\nfunc Refund(db *sql.DB) {\n\t_, _ = db.Exec(\"SELECT id FROM orders\")\n}\n",
		"config/app.yml": "refund:\n  enabled: true\n",
	})
	writeFiles(t, root, map[string]string{
		"refund.go": "package m\n\nimport (\n\t\"database/sql\"\n\t\"os\"\n)\n\nfunc Refund(db *sql.DB) {\n\t_, _ = db.Exec(\"SELECT id FROM orders\")\n" +
			"\t_, _ = db.Exec(\"INSERT INTO refunds (id) VALUES (1)\")\n\t_ = os.Getenv(\"REFUND_LIMIT\")\n}\n",
		"config/app.yml": "refund:\n  enabled: true\n  api_token: tok-9f8e7d6c5b\n",
	})

	rep, code, out := runVerifyJSON(t, root)
	var write, envKey, yamlKey bool
	for _, f := range rep.Findings {
		switch {
		case f.Kind == "new_table_write" && f.Path == "refund.go" && f.Symbol == "Refund" && strings.Contains(f.Summary, "refunds"):
			write = true
		case f.Kind == "new_config_key" && f.Path == "refund.go" && f.Symbol == "REFUND_LIMIT":
			envKey = true
		case f.Kind == "new_config_key" && f.Path == "config/app.yml" && f.Symbol == "refund.api_token":
			yamlKey = true
		case f.Kind == "new_table_write" && strings.Contains(f.Summary, "orders"):
			t.Errorf("orders was read before and after, never newly written: %+v", f)
		}
	}
	if !write || !envKey || !yamlKey {
		t.Fatalf("new write %v, env key %v, yaml key %v; want all three:\n%s", write, envKey, yamlKey, out)
	}
	if rep.count("new_config_key") != 2 {
		t.Errorf("want exactly the two new keys, refund.enabled is not new:\n%s", out)
	}
	if strings.Contains(out, "tok-9f8e7d6c5b") {
		t.Fatalf("a configuration value reached the report:\n%s", out)
	}
	if code != 0 || rep.Disposition != "advisory" {
		t.Errorf("exit %d, disposition %q: a new write or key is a fact to review, not a failure\n%s", code, rep.Disposition, out)
	}
}

// TestVerifyExitCodesUnchangedForCI pins the contract CI relies on:
// 0 pass or advisory, 1 a fact, 2 nothing to verify, so `code < 2` means
// "verified". The diff checks add hard failures only onto 1.
func TestVerifyExitCodesUnchangedForCI(t *testing.T) {
	root := verifyGitRepo(t)
	empty := filepath.Join(t.TempDir(), "changed.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	reset := func() {
		t.Helper()
		gitRun(t, root, "checkout", "--", ".")
		gitRun(t, root, "clean", "-fdq", "-e", ".graphlume")
	}
	cases := []struct {
		name  string
		edit  map[string]string
		args  []string
		code  int
		state string
	}{
		{"clean tree is unverified", nil, nil, 3, "unverified"},
		{"covered body edit passes", map[string]string{
			"store.go": "package m\n\nfunc Save(id string) error {\n\t_ = id\n\treturn nil\n}\n\nfunc Load(id string) string { return id }\n",
		}, nil, 0, "pass"},
		{"leads only are advisory", map[string]string{
			"store.go": "package m\n\nimport \"os\"\n\nfunc Save(id string) error {\n\t_ = os.Getenv(\"SAVE_MODE\")\n\treturn nil\n}\n\nfunc Load(id string) string { return id }\n",
		}, nil, 0, "advisory"},
		{"leads fail on request", map[string]string{
			"store.go": "package m\n\nimport \"os\"\n\nfunc Save(id string) error {\n\t_ = os.Getenv(\"SAVE_MODE\")\n\treturn nil\n}\n\nfunc Load(id string) string { return id }\n",
		}, []string{"--fail-on-leads"}, 1, "advisory"},
		{"broken exact caller fails", map[string]string{
			"store.go": "package m\n\nfunc Save(id string, n int) error { return nil }\n\nfunc Load(id string) string { return id }\n",
		}, nil, 1, "fail"},
		{"credential file fails", map[string]string{".env": "DB_PASSWORD=x\n"}, nil, 1, "fail"},
		{"explicit empty change set is unverified", nil, []string{"--changed-from", empty}, 3, "unverified"},
	}
	for _, tc := range cases {
		reset()
		writeFiles(t, root, tc.edit)
		rep, code, out := runVerifyJSON(t, root, tc.args...)
		if code != tc.code || rep.Disposition != tc.state {
			t.Errorf("%s: exit %d, disposition %q; want %d and %q\n%s", tc.name, code, rep.Disposition, tc.code, tc.state, out)
		}
		if strings.Contains(out, "DB_PASSWORD=x") || strings.Contains(out, "=x\n") {
			t.Errorf("%s: a credential file's content reached the report:\n%s", tc.name, out)
		}
	}
}

// gitCommitAll writes files and commits them on top of HEAD, then re-indexes
// so the index describes the new commit.
func gitCommitAll(t *testing.T, root string, files map[string]string) {
	t.Helper()
	writeFiles(t, root, files)
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "more")
	for _, args := range [][]string{{"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
}

// TestVerifyNamesTheTestsToRun: verify ends with the smallest command that
// runs the tests the index found reaching what changed, and --json carries
// it with the changed files, so CI can put both in a pull-request comment.
// Save's body changes; TestPlace reaches it through Place, a call edge, and
// TestLoad only sits beside it, which is a weaker claim and its own command.
func TestVerifyNamesTheTestsToRun(t *testing.T) {
	parallelTest(t)
	root := verifyGitRepo(t)
	writeFiles(t, root, map[string]string{
		"store.go": "package m\n\nfunc Save(id string) error {\n\t_ = id\n\treturn nil\n}\n\nfunc Load(id string) string { return id }\n",
	})

	out, err := run(t, root, "verify", "--json")
	if code := exitCodeOf(err); code != 0 {
		t.Fatalf("verify --json exit %d:\n%s", code, out)
	}
	var rep struct {
		ChangedFiles []string `json:"changed_files"`
		TestPlan     *struct {
			Commands []struct {
				Dir     string   `json:"dir"`
				Command string   `json:"command"`
				Tests   []string `json:"tests"`
				Signal  string   `json:"signal"`
			} `json:"commands"`
		} `json:"test_plan"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("verify --json: %v\n%s", err, out)
	}
	if strings.Join(rep.ChangedFiles, ",") != "store.go" {
		t.Errorf("changed_files = %v, want [store.go]", rep.ChangedFiles)
	}
	if rep.TestPlan == nil || len(rep.TestPlan.Commands) == 0 {
		t.Fatalf("test_plan = %+v, want commands\n%s", rep.TestPlan, out)
	}
	c := rep.TestPlan.Commands[0]
	if c.Signal != "graph" || strings.Join(c.Tests, ",") != "TestPlace" || !strings.Contains(c.Command, "go test") {
		t.Errorf("first command = %+v, want go test running TestPlace, found through the call edge", c)
	}
	for _, other := range rep.TestPlan.Commands[1:] {
		if other.Signal == "graph" {
			t.Errorf("a second command claims a call edge: %+v", other)
		}
	}

	text, err := run(t, root, "verify")
	if exitCodeOf(err) != 0 || !strings.Contains(text, "Run:") || !strings.Contains(text, c.Command) {
		t.Errorf("verify does not print the Run block:\n%s", text)
	}
}
