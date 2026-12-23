package capability

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/engine"
)

func TestIsTestPath(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"svc/status_test.go":             true,
		"svc/status.go":                  false,
		"api/test_handler.py":            true,
		"api/handler_test.py":            true,
		"web/Button.spec.tsx":            true,
		"web/Button.test.ts":             true,
		"web/Button.tsx":                 false,
		"src/main/java/PaymentTest.java": true,
		"src/main/java/PaymentIT.java":   true,
		"src/main/java/Payment.java":     false,
		"tests/helpers/fixture.go":       true,
		"__tests__/setup.js":             true,
		"e2e/checkout.ts":                true,
		"tests/OrderTest.php":            true,
		"src/Order.php":                  false,
		"benches/bench.rs":               true,
		"internal/tester/tester.go":      false,
		// "Tester.java" must NOT match the Test prefix rule: the prefix only
		// counts when what follows starts a new word.
		"Tester.java": false,
		"":            false,
	}
	for path, want := range cases {
		if got := IsTestPath(path); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestIsTestName(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"TestUpdate":         true,
		"BenchmarkUpdate":    true,
		"FuzzSplit":          true,
		"ExampleClient":      true,
		"test_update":        true,
		"should_fail":        true,
		"PaymentTest":        true,
		"PaymentTests":       true,
		"ParserSpec":         true,
		"Testing":            false, // "ing" does not start a new word
		"updateStatus":       false,
		"testify":            false,
		"contestParticipant": false,
	}
	for name, want := range cases {
		if got := IsTestName(name); got != want {
			t.Errorf("IsTestName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestClassifyTestKind(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path, name string
		want       TestKind
	}{
		{"svc/status_test.go", "TestUpdate", TestKindUnit},
		{"tests/e2e/checkout_test.go", "TestFlow", TestKindE2E},
		{"tests/integration/db_test.go", "TestDB", TestKindIntegration},
		{"src/PaymentIT.java", "shouldPay", TestKindIntegration},
		{"web/Login.spec.ts", "logs in", TestKindUnit},
		// e2e wins over integration when both markers are present: the more
		// specific one is the right answer.
		{"tests/e2e/checkout_integration_test.go", "TestFlow", TestKindE2E},
		// Not a test at all: "unknown" rather than a guess.
		{"svc/status.go", "updateStatus", TestKindUnknown},
	}
	for _, tc := range cases {
		if got := ClassifyTestKind(tc.path, tc.name); got != tc.want {
			t.Errorf("ClassifyTestKind(%q, %q) = %q, want %q", tc.path, tc.name, got, tc.want)
		}
	}
}

func TestSubjectStemAndSiblingDetection(t *testing.T) {
	t.Parallel()
	stems := map[string]string{
		"svc/status_test.go":   "status",
		"api/test_handler.py":  "handler",
		"api/handler_test.py":  "handler",
		"web/Button.spec.tsx":  "Button",
		"web/Button.test.ts":   "Button",
		"src/PaymentTest.java": "Payment",
		// The Test-prefix form names a test only inside a test tree; a bare
		// src/TestPayment.java is as likely a production class as
		// TestHelperFactory.java is, and the tests capability must not
		// classify production code as tests.
		"src/test/java/TestPayment.java": "Payment",
		"src/TestPayment.java":           "",
		"svc/status.go":                  "", // not a test file at all
	}
	for path, want := range stems {
		if got := SubjectStem(path); got != want {
			t.Errorf("SubjectStem(%q) = %q, want %q", path, got, want)
		}
	}

	if !IsSiblingTestFile("svc/status.go", "svc/status_test.go") {
		t.Error("status_test.go is not recognised as the sibling of status.go")
	}
	if !IsSiblingTestFile("web/Button.tsx", "web/Button.spec.tsx") {
		t.Error("Button.spec.tsx is not recognised as the sibling of Button.tsx")
	}
	// The whole point of the narrow definition: a test beside a file is not
	// automatically a test OF that file.
	if IsSiblingTestFile("svc/parse.go", "svc/format_test.go") {
		t.Error("format_test.go claimed as the sibling test of parse.go")
	}
	if IsSiblingTestFile("svc/status.go", "other/status_test.go") {
		t.Error("a test in another directory was treated as co-located")
	}
	if IsSiblingTestFile("svc/status.go", "svc/status.go") {
		t.Error("a file was treated as its own sibling test")
	}
}

func TestTestNameCandidates(t *testing.T) {
	t.Parallel()
	got := map[string]bool{}
	for _, c := range TestNameCandidates("updateStatus") {
		got[c] = true
	}
	for _, want := range []string{
		"TestUpdateStatus", "test_update_status", "UpdateStatusTest",
		"UpdateStatusSpec", "updateStatusTest",
	} {
		if !got[want] {
			t.Errorf("candidate %q not generated; got %v", want, keys(got))
		}
	}
	if len(TestNameCandidates("")) != 0 {
		t.Error("candidates generated for an empty name")
	}
	// Duplicates would make the naming signal probe the same prefix twice.
	seen := map[string]int{}
	for _, c := range TestNameCandidates("Update") {
		seen[c]++
		if seen[c] > 1 {
			t.Fatalf("duplicate candidate %q", c)
		}
	}
}

func TestCamelToSnakeKeepsAcronymsTogether(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"updateStatus": "update_status",
		"HTTPServer":   "http_server",
		"ID":           "id",
		"parse":        "parse",
		"":             "",
	}
	for in, want := range cases {
		if got := camelToSnake(in); got != want {
			t.Errorf("camelToSnake(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConventionalTestSuffix(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"":        true,  // exact match
		"_NotOK":  true,  // Go subtest convention
		"2":       false, // digits let `Sha25` claim TestSha256
		"Status":  false,
		"Handler": false,
	}
	for rest, want := range cases {
		if got := ConventionalTestSuffix(rest); got != want {
			t.Errorf("ConventionalTestSuffix(%q) = %v, want %v", rest, got, want)
		}
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// pytest runs functions named test* (and methods of Test* classes); a helper
// in the same file (_create, make_task) reaches the code it calls but is
// never run on its own. tests listed 83 such helpers as tests to run on a
// real repository.
func TestIsRunnableTestFollowsPytestNaming(t *testing.T) {
	t.Parallel()
	cases := []struct {
		kind, name, path string
		want             bool
	}{
		{"function", "test_create_task", "tests/integration/test_tasks.py", true},
		{"method", "test_rejects_duplicate", "tests/unit/test_tasks.py", true},
		{"class", "TestTaskService", "tests/unit/test_tasks.py", true},
		{"function", "_create", "tests/integration/test_tasks.py", false},
		{"function", "_make_task_at", "tests/integration/test_advance.py", false},
		{"function", "auth_headers", "tests/conftest.py", false},
		{"test", "anything", "tests/test_x.py", true}, // the parser already said so
		// Not Python: unchanged rules.
		{"function", "TestRun", "pkg/run_test.go", true},
		{"function", "helper", "pkg/run_test.go", false},
	}
	for _, c := range cases {
		if got := IsRunnableTest(c.kind, c.name, c.path); got != c.want {
			t.Errorf("IsRunnableTest(%q, %q, %q) = %v, want %v", c.kind, c.name, c.path, got, c.want)
		}
	}
}

// A field of a test class is not a test a runner can run, though it lives
// in a test file; the test methods beside it are.
func TestFieldsOfATestClassAreNotRunnable(t *testing.T) {
	file := "src/test/java/com/pay/service/TransactionServiceTest.java"
	if IsRunnableTest("field", "service", file) || IsRunnableTest("constant", "AMOUNT", file) {
		t.Fatal("a field of a test class counted as a runnable test")
	}
	if !IsRunnableTest("method", "chargesTheCard", file) {
		t.Fatal("a test method in a test file is runnable")
	}
}

func TestIsTestSymbolStrict(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	cases := []struct {
		kind, name, path string
		want             bool
	}{
		{"test", "anything", "pkg/a.go", true},          // the parser decided
		{"function", "TestAdd", "pkg/a_test.go", true},  // test file and test name
		{"function", "setupDB", "pkg/a_test.go", false}, // helper in a test file
		{"function", "LoadTest", "pkg/load.go", false},  // test-shaped name in production code
		{"function", "test_parse", "tests/test_parse.py", true},
		{"method", "buildFixture", "src/test/java/FooTest.java", false},
	}
	for _, c := range cases {
		if got := IsTestSymbol(c.kind, c.name, c.path); got != c.want {
			t.Errorf("IsTestSymbol(%q, %q, %q) = %v, want %v", c.kind, c.name, c.path, got, c.want)
		}
	}
}

func TestIsTestSymbolLooseWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	// Off, a test path alone is still enough: a helper in a test file is test
	// code under the v1.0 rule.
	if !IsTestSymbol("function", "setupDB", "pkg/a_test.go") {
		t.Fatal("the old predicate changed with the switch off")
	}
	// The v1.0 rule's other half — a test-shaped name alone — is gone in both
	// switch positions. It classified production code as tests (LoadTest in
	// load.go, a Go TestConnection in conn.go that go test never runs), which
	// breaks the invariant that the tests capability never reports production
	// code as a test. See TestProductionTestPrefixedNamesAreNotTests.
	if IsTestSymbol("function", "LoadTest", "pkg/load.go") {
		t.Fatal("a test-shaped name in a production file counted as a test with the switch off")
	}
}

// go test runs functions: a type declared in a _test.go file is a fixture
// whatever its name, and was listed as a test to run.
func TestGoTypeInATestFileIsNotRunnable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		kind, name string
		want       bool
	}{
		{"class", "TestServer", false},
		{"interface", "TestBackend", false},
		{"type_alias", "TestID", false},
		{"class", "ExampleConfig", false},
		{"function", "TestServer", true},
		{"function", "BenchmarkServer", true},
		{"method", "TestLogin", true}, // a suite's test method
		{"method", "login", false},
	}
	for _, c := range cases {
		if got := IsRunnableTest(c.kind, c.name, "pkg/server_test.go"); got != c.want {
			t.Errorf("IsRunnableTest(%q, %q) = %v, want %v", c.kind, c.name, got, c.want)
		}
	}
}

// `go test` runs TestXxx whenever the rest does not start with a lower-case
// letter, so Test_readUntilSafeBoundary is a test, not a helper (E2E D4).
func TestGoTestNamesFollowTheGoTestRule(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"Test_readUntilSafeBoundary": true,
		"Test1":                      true,
		"Benchmark_parse":            true,
		"Fuzz_x":                     true,
		"Example_basic":              true,
		"TestÜber":                   true,
		"Testing":                    false,
		"Testify":                    false,
		"Testüber":                   false,
		"helper":                     false,
	}
	for name, want := range cases {
		if got := IsRunnableTest("function", name, "sources/common_test.go"); got != want {
			t.Errorf("IsRunnableTest(%q) = %v, want %v", name, got, want)
		}
		if got := IsTestName(name); got != want {
			t.Errorf("IsTestName(%q) = %v, want %v", name, got, want)
		}
	}
}
