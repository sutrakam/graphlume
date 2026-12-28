package capability

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// markCase is a source file with the lines each of its symbols spans, and
// which of them a runner runs.
type markCase struct {
	path, text string
	syms       []markSym
}

type markSym struct {
	fqn      string
	kind     model.EntityKind
	from, to int
	run      bool
}

func TestAMarkedTestIsToldFromAHelperBesideIt(t *testing.T) {
	const (
		class  = model.KindClass
		method = model.KindMethod
		fun    = model.KindFunction
	)
	for _, c := range []markCase{
		{"src/test/java/PayTest.java", `class PayTest {
  @BeforeEach
  void setUp() { new Pay().charge(0); }
  @Test
  void chargesTheCard() { helper(); }
  @ParameterizedTest
  @CsvSource({"1", "chargesEach(2) @Test"})
  void chargesEach(int n) {}
  private void helper() {}
  // @Test
  void disabledOnce() {}
  @Nested class WhenEmpty {
    @org.junit.jupiter.api.Test void refuses() {}
  }
  @SuppressWarnings("@Test") void quiet() {}
  @UiThreadTest void onUi() {}
  void testing() {}
}`, []markSym{
			{"PayTest", class, 1, 18, true},
			{"PayTest.setUp", method, 2, 3, false},
			{"PayTest.chargesTheCard", method, 4, 5, true},
			{"PayTest.chargesEach", method, 6, 8, true},
			{"PayTest.helper", method, 9, 9, false},
			{"PayTest.disabledOnce", method, 11, 11, false},
			{"PayTest.WhenEmpty", class, 12, 14, true},
			{"PayTest.WhenEmpty.refuses", method, 13, 13, true},
			{"PayTest.quiet", method, 15, 15, false},
			{"PayTest.onUi", method, 16, 16, false},
			{"PayTest.testing", method, 17, 17, false},
		}},
		{"src/test/java/OldTest.java", `class OldTest extends TestCase {
  public void testCharge() {}
  public void testdata() {}
  private void testInner() {}
  public void setUp() {}
}
class SharedTest extends BaseTest {}
class Fixtures { static int paid() { return 1; } }
class TestData { int n() { return 1; } }`, []markSym{
			{"OldTest", class, 1, 6, true},
			{"OldTest.testCharge", method, 2, 2, true},
			{"OldTest.testdata", method, 3, 3, false},
			{"OldTest.testInner", method, 4, 4, false},
			{"OldTest.setUp", method, 5, 5, false},
			{"SharedTest", class, 7, 7, true},
			{"Fixtures", class, 8, 8, false},
			{"Fixtures.paid", method, 8, 8, false},
			{"TestData", class, 9, 9, false},
		}},
		{"src/test/java/NgTest.java", `@Test
public class NgTest {
  public void charges() {}
  @DataProvider public Object[][] rows() { return null; }
  void helper() {}
}`, []markSym{
			{"NgTest", class, 1, 6, true},
			{"NgTest.charges", method, 3, 3, true},
			{"NgTest.rows", method, 4, 4, false},
			{"NgTest.helper", method, 5, 5, false},
		}},
		{"src/test/kotlin/KTest.kt", "class KTest {\n  @Test\n  fun `charges the card`() {}\n  @Test fun one() {}; fun two() {}\n}\n" +
			"@Test fun top() {}\nclass KSpec : StringSpec({ })\n", []markSym{
			{"KTest", class, 1, 5, true},
			{"KTest.charges the card", method, 2, 3, true},
			{"KTest.one", method, 4, 4, true},
			{"KTest.two", method, 4, 4, false},
			{"top", fun, 6, 6, false},
			{"KSpec", class, 7, 7, true},
		}},
		{"Tests/BillTests.cs", `public class BillTests {
  [Fact]
  public void Charges() {}
  [Theory, InlineData(1)]
  public void ChargesEach(int n) {}
  [Obsolete("Fact")]
  public void Old() {}
  [NUnit.Framework.TestCaseAttribute(1)]
  public void Cased(int n) {}
  private void Helper() { rows[Fact] = 1; }
}`, []markSym{
			{"BillTests", class, 1, 11, true},
			{"BillTests.Charges", method, 2, 3, true},
			{"BillTests.ChargesEach", method, 4, 5, true},
			{"BillTests.Old", method, 6, 7, false},
			{"BillTests.Cased", method, 8, 9, true},
			{"BillTests.Helper", method, 10, 10, false},
		}},
		{"Tests/TillTests.swift", `final class TillTests: XCTestCase {
  func testCharges() {}
  func testing(_ n: Int) {}
  func helper() {}
}
struct NewTests {
  @Test("charges twice") func chargesTwice() {}
  func testLike() {}
}`, []markSym{
			{"TillTests", class, 1, 5, true},
			{"TillTests.testCharges", method, 2, 2, true},
			{"TillTests.testing", method, 3, 3, false},
			{"TillTests.helper", method, 4, 4, false},
			{"NewTests", class, 6, 9, true},
			{"NewTests.chargesTwice", method, 7, 7, true},
			{"NewTests.testLike", method, 8, 8, false},
		}},
	} {
		var syms []model.Symbol
		for i, s := range c.syms {
			syms = append(syms, model.Symbol{ID: int64(i + 1), Kind: s.kind, Name: lastSegment(s.fqn), FQN: c.path + ":" + s.fqn,
				Range: model.Range{Start: model.Position{Line: s.from}, End: model.Position{Line: s.to}}})
		}
		got := map[int64]bool{}
		markFile(c.path, c.text, syms, got)
		for i, s := range c.syms {
			if run, judged := got[int64(i+1)]; !judged || run != s.run {
				t.Errorf("%s: %s is runnable = %v (judged %v), want %v", c.path, s.fqn, run, judged, s.run)
			}
		}
	}
}

// Text a scan cannot finish reading loses a mark and never invents one.
func TestWithoutProseKeepsOnlyTheDeclaration(t *testing.T) {
	for in, want := range map[string]string{
		`@A("x)") void f()`:   "@A(.) void f()",
		"/* @Test */ void f(": "  void f(",
		"a ( ) b(c(d))":       "a () b(.)",
		"'\\'' f":             " f",
		`"""a "b" """ f`:      " f",
	} {
		if got := withoutProse(in); got != want {
			t.Errorf("withoutProse(%q) = %q, want %q", in, got, want)
		}
	}
	if marksTests("a_test.go") || marksTests("tests/test_a.py") || !marksTests("a/T.java") {
		t.Error("the languages whose tests carry a mark are Java, Kotlin, C# and Swift")
	}
	if strings.Contains(withoutProse("/* open"), "open") {
		t.Error("an unclosed comment was read as code")
	}
}
