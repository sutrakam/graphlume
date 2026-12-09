package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// defaultTestBudgetSeconds is what one test may take in a default
// `go test ./internal/cli` run. A test that needs longer is end to end: it
// calls skipUnlessSlow and runs under -tags slow, in the release gate.
const defaultTestBudgetSeconds = 20.0

// overBudgetTests reads `go test -json` output and returns "Name (12.3s)" for
// every top-level test that passed or failed over the budget, slowest first.
// Subtests are part of their parent's time, so only the parent is named.
func overBudgetTests(r io.Reader, budget float64) ([]string, error) {
	type event struct {
		Action  string
		Test    string
		Elapsed float64
	}
	type slow struct {
		name string
		secs float64
	}
	var found []slow
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("not go test -json output: %q: %w", line, err)
		}
		if e.Test == "" || strings.Contains(e.Test, "/") || (e.Action != "pass" && e.Action != "fail") {
			continue
		}
		if e.Elapsed > budget {
			found = append(found, slow{e.Test, e.Elapsed})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.Slice(found, func(i, j int) bool { return found[i].secs > found[j].secs })
	out := make([]string, 0, len(found))
	for _, s := range found {
		out = append(out, fmt.Sprintf("%s (%.1fs)", s.name, s.secs))
	}
	return out, nil
}

func TestNoDefaultCLITestExceedsBudget(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "gotest", "slow_default_run.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := overBudgetTests(f, defaultTestBudgetSeconds)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"TestSlowWalk (47.3s)", "TestSlowFailure (20.5s)"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("over-budget tests = %v, want %v (a subtest, a skip or a test at 19.9s must not be named)", got, want)
	}
}

// slowEndToEndTests were measured over the budget in a default run (2026-12:
// the provision matrix, index pull against a built binary, the demo-workspace
// walks, install.sh with a provenance check). Each must stay behind
// skipUnlessSlow, so the default run stays under the budget.
var slowEndToEndTests = map[string]string{
	"TestProvisionPolicyMatrix":                           "policy_matrix_test.go",
	"TestIndexPullRefusesStoredPathsOutsideTheRepository": "pull_contain_test.go",
	"TestHistoryWalkOnTheDemoWorkspace":                   "history_walk_test.go",
	"TestDiscoveryToolsOnTheDemoWorkspace":                "discovery_fixture_test.go",
	"TestIndexPullRefusesHostileZips":                     "index_artifact_test.go",
	"TestIndexPullRedactsStoredFileText":                  "pull_filetext_redact_test.go",
	"TestInstallShVerifiesProvenanceWhenItCan":            "installers_test.go",
}

func TestSlowEndToEndTestsAreBehindTheSlowTag(t *testing.T) {
	for name, file := range slowEndToEndTests {
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, d := range af.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Name.Name != name {
				continue
			}
			found = true
			called := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "skipUnlessSlow" {
						called = true
					}
				}
				return true
			})
			if !called {
				t.Errorf("%s (%s) takes over %.0fs and does not call skipUnlessSlow(t)", name, file, defaultTestBudgetSeconds)
			}
		}
		if !found {
			t.Errorf("%s not found in %s; update slowEndToEndTests", name, file)
		}
	}
}
