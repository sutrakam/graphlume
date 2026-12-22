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
	"time"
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
	parallelTest(t)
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
// walks, install.sh with a provenance check, every exit-code gate through its
// real command). Each must stay behind
// skipUnlessSlow, so the default run stays under the budget.
var slowEndToEndTests = map[string]string{
	"TestProvisionPolicyMatrixAuto":                       "policy_matrix_test.go",
	"TestProvisionPolicyMatrixNever":                      "policy_matrix_test.go",
	"TestProvisionPolicyMatrixPrompt":                     "policy_matrix_test.go",
	"TestIndexPullRefusesStoredPathsOutsideTheRepository": "pull_contain_test.go",
	"TestHistoryWalkOnTheDemoWorkspace":                   "history_walk_test.go",
	"TestDiscoveryToolsOnTheDemoWorkspace":                "discovery_fixture_test.go",
	"TestIndexPullRefusesHostileZips":                     "index_artifact_test.go",
	"TestIndexPullRedactsStoredFileText":                  "pull_filetext_redact_test.go",
	"TestInstallShVerifiesProvenanceWhenItCan":            "installers_test.go",
	"TestExitCodeGatesThroughRealCommands":                "exitcodes_gates_test.go",
}

func TestSlowEndToEndTestsAreBehindTheSlowTag(t *testing.T) {
	parallelTest(t)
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

// A default whole-package run over defaultRunBudget fails, naming the time;
// a filtered, repeated, race, coverage or slow-tag run is not held to it.
func TestDefaultRunBudgetFailsAnOverlongDefaultRun(t *testing.T) {
	parallelTest(t)
	def := runShape{}
	if err := checkRunBudget(def, defaultRunBudget-time.Second); err != nil {
		t.Errorf("a run inside the budget: %v", err)
	}
	err := checkRunBudget(def, defaultRunBudget+time.Second)
	over, budget := (defaultRunBudget + time.Second).String(), defaultRunBudget.String()
	if err == nil || !strings.Contains(err.Error(), "took "+over) || !strings.Contains(err.Error(), "its "+budget+" budget") {
		t.Errorf("a default run over the budget: %v, want it named with the budget", err)
	}
	for _, shape := range []runShape{{filtered: true}, {repeated: true}, {race: true}, {cover: true}, {slow: true}} {
		if err := checkRunBudget(shape, time.Hour); err != nil {
			t.Errorf("%+v: %v, want no budget", shape, err)
		}
	}
}

// slowHelpers drive an end to end run: an index pull through a stand-in gh,
// or install.sh over a laid-out release. Every test that reaches one runs
// only under the slow tag, as the card's provision, pull and installer
// tests do.
var slowHelpers = []string{"installFakeGH", "runInstallSh", "installShReleaseFor"}

func TestEndToEndHelpersRunOnlyUnderTheSlowTag(t *testing.T) {
	s := loadTestSources(t)
	for name, fn := range s.funcs {
		if !strings.HasPrefix(name, "Test") || name == "TestMain" {
			continue
		}
		for _, h := range slowHelpers {
			if !s.reaches(fn, h) {
				continue
			}
			if !callsSkipUnlessSlow(fn) {
				t.Errorf("%s reaches %s, an end-to-end run, and does not call skipUnlessSlow(t)", name, h)
			}
			break
		}
	}
}

// callsSkipUnlessSlow reports whether fn's own body calls skipUnlessSlow.
func callsSkipUnlessSlow(fn *ast.FuncDecl) bool {
	called := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "skipUnlessSlow" {
				called = true
			}
		}
		return true
	})
	return called
}
