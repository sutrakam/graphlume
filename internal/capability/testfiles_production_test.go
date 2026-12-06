package capability

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

// Invariant: the tests capability must not classify production code as tests.
// A class named TestHelperFactory under src/main/java is production code that
// happens to start with "Test", and a Go func TestConnection in conn.go is
// never run by `go test` (only a _test.go file's TestXxx is). Neither switch
// position may call either of them a test.
func TestProductionTestPrefixedNamesAreNotTests(t *testing.T) {
	for _, on := range []bool{false, true} {
		restore := engine.SwapEdgeCorrectness(on)
		for _, c := range []struct{ kind, name, path string }{
			{"function", "TestConnection", "internal/db/conn.go"},
			{"class", "TestHelperFactory", "src/main/java/com/acme/TestHelperFactory.java"},
			{"class", "TestConnection", "src/main/java/com/acme/db/TestConnection.java"},
			{"class", "TestDataBuilder", "src/Acme.Core/TestDataBuilder.cs"},
			{"function", "TestButton", "web/src/components/TestButton.tsx"},
		} {
			if IsTestPath(c.path) {
				t.Errorf("edge_correctness=%v: IsTestPath(%q) = true for a production file", on, c.path)
			}
			if IsTestSymbol(c.kind, c.name, c.path) {
				t.Errorf("edge_correctness=%v: IsTestSymbol(%q, %q) = true for production code", on, c.name, c.path)
			}
			if IsRunnableTest(c.kind, c.name, c.path) {
				t.Errorf("edge_correctness=%v: IsRunnableTest(%q, %q) = true for production code", on, c.name, c.path)
			}
		}
		restore()
	}
}

// The Test-prefix filename convention still holds where it is real: under a
// test directory, a Gradle test source set, or a .NET test project.
func TestTestPrefixedFilesInTestTreesAreTests(t *testing.T) {
	t.Parallel()
	for _, p := range []string{
		"src/test/java/com/acme/TestFoo.java",
		"src/androidTest/java/com/acme/TestFoo.java",
		"src/integrationTest/kotlin/com/acme/TestFoo.kt",
		"tests/TestRunner.py",
		"Acme.Core.Tests/TestDataBuilderTests.cs",
		"Acme.Core.Tests/TestOrders.cs",
		"src/Acme.Core.Tests/Orders/TestOrders.cs",
		"AcmeTests/TestOrders.swift",
		"__tests__/TestWidget.js",
	} {
		if !IsTestPath(p) {
			t.Errorf("IsTestPath(%q) = false, want true", p)
		}
	}
	// SubjectStem still recovers the subject from the prefix form.
	if got := SubjectStem("src/test/java/com/acme/TestFoo.java"); got != "Foo" {
		t.Errorf("SubjectStem(TestFoo.java under src/test) = %q, want Foo", got)
	}
	if got := SubjectStem("src/main/java/com/acme/TestHelperFactory.java"); got != "" {
		t.Errorf("SubjectStem(production TestHelperFactory.java) = %q, want empty", got)
	}
}
