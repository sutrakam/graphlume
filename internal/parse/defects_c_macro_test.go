package parse

import "testing"

// A macro used in a function stands for its body: the calls the body makes are
// made by the function. This is what a test written with Unity or CMock reads
// like, and a reference to the macro alone hid every call behind it.
func TestCMacroUseStandsForTheCallsInItsBody(t *testing.T) {
	res := parse(t, "t.c", `#include "spy.h"
#define BEGIN startSpy(); if (1) {
#define END } endSpy(); Print("x");
#define ASSERT_EQ(a, b) AssertNum((a), (b))
#define ASSERT_EQ_INT(a, b) ASSERT_EQ((a), (b))
void test_a(void)
{
    BEGIN
    ASSERT_EQ_INT(1, 2);
    END
}
`)
	wantList(t, "references", refRows(res), []string{
		// the bodies of the two function-like macros, and the use of
		// ASSERT_EQ_INT: the macro it calls on the way, and what that calls
		"reference.call ASSERT_EQ recv=/bare args=?",
		"reference.call ASSERT_EQ recv=/bare args=?",
		"reference.call ASSERT_EQ_INT recv=/bare args=?",
		"reference.call AssertNum recv=/bare args=?",
		"reference.call AssertNum recv=/bare args=?",
		// the two object-like macros, which are no symbols
		"reference.call Print recv=/bare args=?",
		"reference.call endSpy recv=/bare args=?",
		"reference.call startSpy recv=/bare args=?",
	})
}

// What looks like a call in a body and is not one: a declaration, a member, a
// keyword, a parameter, the macro's own name, a string, a comment, a pasted name.
func TestCMacroBodyReadsOnlyCalls(t *testing.T) {
	res := parse(t, "t.c", `#define M(fn, x) do { int local(int); fn(x); obj.field(1); p->call(2); sizeof(x); \
    real(x); /* ghost(1) */ log("text(1)"); glue_##x(3); M(x, 1); return keep(2); } while (0)
void f(void) { M(a, 1); }
`)
	got := map[string]bool{}
	for _, r := range refRows(res) {
		got[r] = true
	}
	for _, want := range []string{"real", "log", "keep"} {
		if !got["reference.call "+want+" recv=/bare args=?"] {
			t.Errorf("%s is a call and was not read: %v", want, refRows(res))
		}
	}
	for _, not := range []string{"local", "fn", "field", "call", "sizeof", "ghost", "text", "glue_"} {
		if got["reference.call "+not+" recv=/bare args=?"] {
			t.Errorf("%s is no call but was read: %v", not, refRows(res))
		}
	}
}

// A use of a macro in a conditional directive, a member or a function of the
// same name as a function-like macro without a call is no use.
func TestCMacroNameThatIsNotAUse(t *testing.T) {
	res := parse(t, "t.c", `#define TRACE trace_point();
#define show(x) emit(x)
int show_count;
void f(struct s *p)
{
#ifdef TRACE
    p->TRACE = 1;
#endif
    int show = 2;
    g(show);
}
`)
	// `show(x)` calls emit(x) in its own body (a reference of the macro);
	// nothing else may: TRACE is only tested and a member, and `show` is a
	// variable, so trace_point() is not called by f.
	wantList(t, "references", refRows(res), []string{
		"reference.call emit recv=/bare args=?",
		"reference.call g recv=/bare args=?",
	})
}

// A test written behind a registration macro, `TEST(name) { ... }`, is a
// function to the grammar with the macro as its type and `(name)` as its
// declarator, and no parameter list. A definition with no parameter list is
// no C function, so the parenthesised name is the function the macro defines,
// and the calls in the body are its calls rather than the file's top level.
func TestCMacroDefinedFunctionIsNamedByItsArgument(t *testing.T) {
	res := parse(t, "t.c", `#include "unittest.h"
static int helper(int x) { return x; }
TEST(first_case)
{
    helper(3);
}
int (paren)(void) { return 0; }
static int value = (limit);
`)
	wantList(t, "symbols", symbolNames(res), []string{"helper", "first_case", "paren", "value"})
	for _, s := range res.Symbols {
		if s.Name == "first_case" && (s.Range.Start.Line != 3 || s.Range.End.Line != 6) {
			t.Errorf("first_case spans %+v, want lines 3-6", s.Range)
		}
	}
}
