package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// files is a Workspace over an in-memory set of project files.
type files map[string]string

func (f files) ReadFile(rel string) ([]byte, bool) {
	s, ok := f[rel]
	return []byte(s), ok
}

func runHit(name, fqn, path string, sig Signal, conf model.Confidence) TestHit {
	return TestHit{
		Symbol:     capability.Symbol{Name: name, FQN: fqn, Kind: "function", FilePath: path},
		Signals:    []SignalMatch{{Signal: sig, Confidence: conf}},
		Strongest:  sig,
		Confidence: conf,
		Runnable:   true,
	}
}

func TestTestPlanMinimalCommands(t *testing.T) {
	t.Parallel()
	ws := files{
		"go.mod":                         "module example.com/x\n",
		"tools/go.mod":                   "module example.com/tools\n",
		"web/package.json":               `{"devDependencies":{"jest":"29.7.0"}}`,
		"ui/package.json":                `{"devDependencies":{"vitest":"1.6.0"}}`,
		"svc/pom.xml":                    "<project/>",
		"app/build.gradle.kts":           "plugins { java }",
		"app/gradlew":                    "#!/bin/sh",
		"plain/package.json":             `{"devDependencies":{"mocha":"10.0.0"}}`,
		"py/tests/conftest.py":           "",
		"internal/store/store_test.go":   "",
		"internal/store/bench_test.go":   "",
		"tools/cmd/gen/gen_test.go":      "",
		"py/tests/test_orders.py":        "",
		"web/src/cart.test.ts":           "",
		"ui/src/view.test.tsx":           "",
		"svc/src/test/java/OrderIT.java": "",
	}
	hits := []TestHit{
		runHit("TestSave", "internal/store/store_test.go:TestSave", "internal/store/store_test.go", SignalGraph, model.ConfidenceExact),
		runHit("TestLoad", "internal/store/store_test.go:TestLoad", "internal/store/store_test.go", SignalGraph, model.ConfidenceHigh),
		runHit("BenchmarkSave", "internal/store/bench_test.go:BenchmarkSave", "internal/store/bench_test.go", SignalGraph, model.ConfidenceHigh),
		runHit("TestGen", "tools/cmd/gen/gen_test.go:TestGen", "tools/cmd/gen/gen_test.go", SignalGraph, model.ConfidenceHigh),
		runHit("TestStoreNaming", "internal/store/store_test.go:TestStoreNaming", "internal/store/store_test.go", SignalNaming, model.ConfidenceMedium),
		runHit("test_place", "py/tests/test_orders.py:test_place", "py/tests/test_orders.py", SignalGraph, model.ConfidenceHigh),
		runHit("test_cancel", "py/tests/test_orders.py:OrdersTest.test_cancel", "py/tests/test_orders.py", SignalGraph, model.ConfidenceHigh),
		runHit("addsItem", "web/src/cart.test.ts:addsItem", "web/src/cart.test.ts", SignalGraph, model.ConfidenceHigh),
		runHit("renders", "ui/src/view.test.tsx:renders", "ui/src/view.test.tsx", SignalGraph, model.ConfidenceHigh),
		runHit("placesOrder", "svc/src/test/java/OrderIT.java:OrderIT.placesOrder", "svc/src/test/java/OrderIT.java", SignalGraph, model.ConfidenceHigh),
		runHit("cancels", "svc/src/test/java/OrderIT.java:OrderIT.cancels", "svc/src/test/java/OrderIT.java", SignalGraph, model.ConfidenceHigh),
		runHit("rejects", "app/src/test/kotlin/CartTest.kt:CartTest.rejects", "app/src/test/kotlin/CartTest.kt", SignalGraph, model.ConfidenceHigh),
		runHit("works", "plain/a.test.js:works", "plain/a.test.js", SignalGraph, model.ConfidenceHigh),
		runHit("test_it", "lib/test_it.rb:test_it", "lib/test_it.rb", SignalGraph, model.ConfidenceHigh),
	}
	helper := runHit("seed", "internal/store/store_test.go:seed", "internal/store/store_test.go", SignalGraph, model.ConfidenceHigh)
	helper.Runnable = false
	hits = append(hits, helper)

	plan := MinimalCommands(hits, ws)

	type row struct {
		Runner  Runner
		Dir     string
		Command string
		Signal  Signal
		Conf    model.Confidence
	}
	var got []row
	for _, c := range plan.Commands {
		got = append(got, row{c.Runner, c.Dir, c.Command, c.Signal, c.Confidence})
	}
	want := []row{
		{RunnerGo, ".", "go test -race ./internal/store -run '^(TestLoad|TestSave)$' -bench '^(BenchmarkSave)$'", SignalGraph, model.ConfidenceHigh},
		{RunnerGo, "tools", "go test -race ./cmd/gen -run '^(TestGen)$'", SignalGraph, model.ConfidenceHigh},
		{RunnerGradle, "app", "./gradlew test --tests CartTest.rejects", SignalGraph, model.ConfidenceHigh},
		{RunnerJest, "web", "npx jest --runTestsByPath src/cart.test.ts", SignalGraph, model.ConfidenceHigh},
		{RunnerMaven, "svc", "mvn test -Dtest='OrderIT#cancels+placesOrder'", SignalGraph, model.ConfidenceHigh},
		{RunnerPytest, ".", "python -m pytest py/tests/test_orders.py -k 'test_cancel or test_place'", SignalGraph, model.ConfidenceHigh},
		{RunnerVitest, "ui", "npx vitest run src/view.test.tsx", SignalGraph, model.ConfidenceHigh},
		{RunnerGo, ".", "go test -race ./internal/store -run '^(TestStoreNaming)$'", SignalNaming, model.ConfidenceMedium},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands:\n got %+v\nwant %+v", got, want)
	}

	// The proven tests come first and the convention-only test is run apart:
	// the signal label of every command is the one its tests share.
	if want := []string{"BenchmarkSave", "TestLoad", "TestSave"}; !reflect.DeepEqual(plan.Commands[0].Tests, want) {
		t.Errorf("first command's tests = %v, want %v", plan.Commands[0].Tests, want)
	}

	var unplanned []string
	for _, u := range plan.Unplanned {
		unplanned = append(unplanned, u.Test+": "+u.Reason)
	}
	wantUnplanned := []string{
		"test_it: no runner command is written for .rb tests",
		"works: plain/package.json names neither jest nor vitest",
	}
	if !reflect.DeepEqual(unplanned, wantUnplanned) {
		t.Errorf("unplanned:\n got %q\nwant %q", unplanned, wantUnplanned)
	}

	// A helper is never planned: it is not run on its own.
	for _, c := range plan.Commands {
		for _, n := range c.Tests {
			if n == "seed" {
				t.Errorf("helper seed planned in %q", c.Command)
			}
		}
	}

	// Deterministic: the same hits in another order give the same plan.
	rev := make([]TestHit, len(hits))
	for i := range hits {
		rev[len(hits)-1-i] = hits[i]
	}
	if again := MinimalCommands(rev, ws); !reflect.DeepEqual(again, plan) {
		t.Errorf("plan depends on input order:\n got %+v\nwant %+v", again, plan)
	}
}

func TestTestPlanRunsWholeFileForFileLevelTests(t *testing.T) {
	t.Parallel()
	ws := files{"web/package.json": `{"scripts":{"test":"vitest"}}`}
	top := runHit("(top level of web/a.test.js)", "web/a.test.js:(top level of web/a.test.js)", "web/a.test.js",
		SignalGraph, model.ConfidenceHigh)
	top.Symbol.Kind = registry.FileCallerKind
	java := runHit("(top level of OrderTest.java)", "OrderTest.java:(top level)", "svc/OrderTest.java",
		SignalGraph, model.ConfidenceHigh)
	java.Symbol.Kind = registry.FileCallerKind
	plan := MinimalCommands([]TestHit{top, java}, files{
		"web/package.json": ws["web/package.json"],
		"svc/pom.xml":      "<project/>",
	})
	var got []string
	for _, c := range plan.Commands {
		got = append(got, c.Dir+": "+c.Command)
	}
	want := []string{
		"svc: mvn test -Dtest=OrderTest",
		"web: npx vitest run a.test.js",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTestPlanQuotesPathsThatNeedIt(t *testing.T) {
	t.Parallel()
	ws := files{"package.json": `{"devDependencies":{"jest":"29.7.0"}}`}
	plan := MinimalCommands([]TestHit{
		runHit("x", "my dir/it's.test.js:x", "my dir/it's.test.js", SignalGraph, model.ConfidenceHigh),
	}, ws)
	if len(plan.Commands) != 1 {
		t.Fatalf("commands = %+v", plan.Commands)
	}
	if want := `npx jest --runTestsByPath 'my dir/it'\''s.test.js'`; plan.Commands[0].Command != want {
		t.Errorf("command = %q, want %q", plan.Commands[0].Command, want)
	}
}

func TestRootWorkspaceReadsInsideTheRootOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := RootWorkspace(root)
	if b, ok := ws.ReadFile("go.mod"); !ok || string(b) != "module x\n" {
		t.Errorf("go.mod = %q, %t", b, ok)
	}
	for _, rel := range []string{"absent.json", "../go.mod", "/etc/hosts"} {
		if _, ok := ws.ReadFile(rel); ok {
			t.Errorf("ReadFile(%q) succeeded", rel)
		}
	}
	if _, ok := RootWorkspace("").ReadFile("go.mod"); ok {
		t.Error("an empty root read a file")
	}
}

// TestStrongestPerTestRunsASharedTestOnce: a test found for two changed
// symbols, once through a call edge and once by its name, is planned once,
// under the stronger claim, whichever lookup found it first.
func TestStrongestPerTestRunsASharedTestOnce(t *testing.T) {
	t.Parallel()
	ws := files{"go.mod": "module example.com/x\n", "store/store_test.go": ""}
	withID := func(h TestHit, id int64) TestHit { h.ID = id; return h }
	byName := withID(runHit("TestSave", "store/store_test.go:TestSave", "store/store_test.go", SignalNaming, model.ConfidenceMedium), 7)
	byEdge := withID(runHit("TestSave", "store/store_test.go:TestSave", "store/store_test.go", SignalGraph, model.ConfidenceMedium), 7)
	other := withID(runHit("TestLoad", "store/store_test.go:TestLoad", "store/store_test.go", SignalGraph, model.ConfidenceExact), 8)

	for _, order := range [][]TestHit{{byName, other, byEdge}, {byEdge, other, byName}} {
		got := StrongestPerTest(order)
		if len(got) != 2 {
			t.Fatalf("StrongestPerTest kept %d hits, want one per test: %+v", len(got), got)
		}
		for _, h := range got {
			if h.ID == 7 && h.Strongest != SignalGraph {
				t.Errorf("TestSave kept by %s, want the call edge over the name match at equal confidence", h.Strongest)
			}
		}
		plan := MinimalCommands(got, ws)
		if len(plan.Commands) != 1 || !reflect.DeepEqual(plan.Commands[0].Tests, []string{"TestLoad", "TestSave"}) {
			t.Errorf("plan = %+v, want one command running TestLoad and TestSave", plan.Commands)
		}
	}
}

func TestRunCommandLineQuotesDirectorySafely(t *testing.T) {
	root := t.TempDir()
	dangerDir := "a b'$(touch x)"
	dirPath := filepath.Join(root, dangerDir)
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := RunCommand{
		Dir:     dangerDir,
		Command: "touch inside.marker",
	}
	line := cmd.CommandLine()

	// Execute via sh -c inside root
	shCmd := exec.Command("sh", "-c", line)
	shCmd.Dir = root
	if out, err := shCmd.CombinedOutput(); err != nil {
		t.Fatalf("sh -c %q failed: %v\n%s", line, err, out)
	}

	// Assert no file named x in root
	if _, err := os.Stat(filepath.Join(root, "x")); err == nil {
		t.Fatal("security defect: file 'x' was created by shell injection from directory name!")
	}
	// Assert inside.marker was created inside dirPath
	if _, err := os.Stat(filepath.Join(dirPath, "inside.marker")); err != nil {
		t.Fatalf("inside.marker was not created in %s: %v", dirPath, err)
	}
}

// Wider is runnable as it stands, runs at least the tests of the command it
// replaces, and is the narrowest that fits.
func TestWiderRunCommand(t *testing.T) {
	t.Parallel()
	ws := files{
		"go.mod": "module example.com/x\n", "root_test.go": "",
		"web/package.json":     `{"devDependencies":{"jest":"29.7.0"}}`,
		"ui/package.json":      `{"devDependencies":{"vitest":"1.6.0"}}`,
		"svc/pom.xml":          "<project/>",
		"app/build.gradle.kts": "plugins { java }", "app/gradlew": "#!/bin/sh",
		"py/tests/conftest.py": "",
	}
	hit := func(name, fqn, path string) TestHit {
		return runHit(name, fqn, path, SignalGraph, model.ConfidenceHigh)
	}
	for _, c := range []struct {
		name  string
		hits  []TestHit
		limit int
		want  string
	}{
		{"go", []TestHit{hit("TestSave", "internal/store/a_test.go:TestSave", "internal/store/a_test.go"),
			hit("TestLoad", "internal/store/b_test.go:TestLoad", "internal/store/b_test.go")}, 1, "go test -race ./internal/store"},
		{"go benchmark", []TestHit{hit("BenchmarkSave", "internal/store/a_test.go:BenchmarkSave", "internal/store/a_test.go")},
			1, "go test -race ./internal/store -bench ."},
		{"go root", []TestHit{hit("TestRoot", "root_test.go:TestRoot", "root_test.go")}, 1, "go test -race ."},
		{"pytest files", []TestHit{hit("test_a", "py/tests/test_a.py:test_a", "py/tests/test_a.py"),
			hit("test_b", "py/tests/test_b.py:test_b", "py/tests/test_b.py")}, 200, "python -m pytest py/tests/test_a.py py/tests/test_b.py"},
		{"pytest folder", []TestHit{hit("test_a", "py/tests/test_a.py:test_a", "py/tests/test_a.py"),
			hit("test_b", "py/tests/test_b.py:test_b", "py/tests/test_b.py")}, 40, "python -m pytest py/tests"},
		{"jest", []TestHit{hit("adds", "web/src/cart.test.ts:adds", "web/src/cart.test.ts")}, 200, "cd web && npx jest --runTestsByPath src/cart.test.ts"},
		{"vitest", []TestHit{hit("adds", "ui/src/cart.test.ts:adds", "ui/src/cart.test.ts")}, 200, "cd ui && npx vitest run src/cart.test.ts"},
		{"vitest, no room", []TestHit{hit("adds", "ui/src/cart.test.ts:adds", "ui/src/cart.test.ts")}, 1, "cd ui && npx vitest run"},
		{"maven", []TestHit{hit("places", "svc/src/test/java/OrderIT.java:OrderIT.places", "svc/src/test/java/OrderIT.java"),
			hit("cancels", "svc/src/test/java/OrderIT.java:OrderIT.cancels", "svc/src/test/java/OrderIT.java")}, 200, "cd svc && mvn test -Dtest=OrderIT"},
		{"gradle", []TestHit{hit("rejects", "app/src/test/kotlin/CartTest.kt:CartTest.rejects", "app/src/test/kotlin/CartTest.kt"),
			hit("adds", "app/src/test/kotlin/CartTest.kt:CartTest.adds", "app/src/test/kotlin/CartTest.kt")}, 200, "cd app && ./gradlew test --tests CartTest"},
	} {
		plan := MinimalCommands(c.hits, ws)
		if len(plan.Commands) != 1 {
			t.Errorf("%s: %d commands, want 1: %+v", c.name, len(plan.Commands), plan)
			continue
		}
		if got := plan.Commands[0].Wider(c.limit); got != c.want {
			t.Errorf("%s: %q, want %q (from %q)", c.name, got, c.want, plan.Commands[0].CommandLine())
		}
	}
}

// countedFiles counts how often each file is asked for.
type countedFiles struct {
	files
	reads map[string]int
}

func (c countedFiles) ReadFile(rel string) ([]byte, bool) {
	c.reads[rel]++
	return c.files.ReadFile(rel)
}

// Tests share the directories their build files are looked for in, so one plan
// reads each file once however many tests it has. The next plan reads again:
// the file may have changed.
func TestOnePlanReadsEachBuildFileOnce(t *testing.T) {
	t.Parallel()
	ws := countedFiles{files: files{"go.mod": "module example.com/x\n", "web/package.json": `{"devDependencies":{"jest":"29.7.0"}}`}, reads: map[string]int{}}
	var hits []TestHit
	for _, n := range []string{"TestA", "TestB", "TestC"} {
		hits = append(hits,
			runHit(n, "a/b/c/x_test.go:"+n, "a/b/c/x_test.go", SignalGraph, model.ConfidenceHigh),
			runHit(n, "web/src/x.test.ts:"+n, "web/src/x.test.ts", SignalGraph, model.ConfidenceHigh))
	}
	plan := MinimalCommands(hits, ws)
	if len(plan.Commands) != 2 || len(plan.Unplanned) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
	if len(ws.reads) < 5 {
		t.Fatalf("only %v was read, so nothing was checked", ws.reads)
	}
	for f, n := range ws.reads {
		if n != 1 {
			t.Errorf("%s was read %d times in one plan", f, n)
		}
	}

	ws.files["web/package.json"] = `{"devDependencies":{"vitest":"1.6.0"}}`
	again := MinimalCommands(hits, ws)
	if !reflect.DeepEqual(again.Commands[0], plan.Commands[0]) || again.Commands[1].Runner != RunnerVitest {
		t.Errorf("the second plan kept a build file's old text: %+v", again.Commands)
	}
}

// A test of a nested JVM class is selected by the name the runner knows it by,
// quoted from the shell, and a function outside any class, which no JVM runner
// selects, is run by hand.
func TestNestedJVMClassesAndTopLevelKotlinFunctions(t *testing.T) {
	t.Parallel()
	ws := files{"m/pom.xml": "<project/>", "g/build.gradle.kts": "plugins { java }"}
	plan := MinimalCommands([]TestHit{
		runHit("refuses", "m/src/test/java/PayTest.java:PayTest.WhenEmpty.refuses", "m/src/test/java/PayTest.java", SignalGraph, model.ConfidenceHigh),
		runHit("refuses", "g/src/test/java/PayTest.java:PayTest.WhenEmpty.refuses", "g/src/test/java/PayTest.java", SignalGraph, model.ConfidenceHigh),
		runHit("charges", "g/src/test/kotlin/pay.kt:charges", "g/src/test/kotlin/pay.kt", SignalGraph, model.ConfidenceHigh),
	}, ws)
	var got []string
	for _, c := range plan.Commands {
		got = append(got, c.Command)
	}
	want := []string{"gradle test --tests 'PayTest$WhenEmpty.refuses'", "mvn test -Dtest='PayTest$WhenEmpty#refuses'"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("commands = %q, want %q", got, want)
	}
	if len(plan.Unplanned) != 1 || plan.Unplanned[0].Test != "charges" {
		t.Errorf("unplanned = %+v, want the top-level function alone", plan.Unplanned)
	}
}

func TestWithNamesShortensTheListsAndNotTheCommand(t *testing.T) {
	t.Parallel()
	plan := TestPlan{Commands: []RunCommand{{Command: "run a b c", Tests: []string{"a", "b", "c"}}, {Command: "run d", Tests: []string{"d"}}}}
	short := plan.WithNames(2)
	if c := short.Commands[0]; c.Command != "run a b c" || len(c.Tests) != 2 || c.TestsTotal != 3 {
		t.Errorf("long command = %+v", c)
	}
	if c := short.Commands[1]; len(c.Tests) != 1 || c.TestsTotal != 0 {
		t.Errorf("short command = %+v", c)
	}
	if len(plan.Commands[0].Tests) != 3 {
		t.Error("the plan itself was changed")
	}
}
