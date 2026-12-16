package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// # Mock expectations are not calls
//
// googlemock writes an expectation as a macro call whose second argument looks
// like a call of the mocked method:
//
//	EXPECT_CALL(handler, OnScalar(_, "?", 0, "foo"));
//	ON_CALL(*mock, Get(1)).WillByDefault(Return(3));
//
// `OnScalar(...)` is not evaluated there: the macro takes the method's name and
// its argument matchers and builds an expectation object. Read as a call it was
// bound, by the name alone, to every function of that name the repository
// defines: yaml-cpp's tests bound 4,664 such expectations to the virtual
// methods of an unrelated event-handler class, and not one of the 81 edges
// judged by hand was a call.
//
// The tag is dropped when its call is a direct argument of EXPECT_CALL or
// ON_CALL. The receiver
// argument and the matchers inside the method's own parentheses are not
// touched: `Return(3)` and `Eq(x)` are real calls of real functions.
func init() {
	treeTagAdders["cpp"] = dropMockExpectations
}

var mockExpectationMacros = map[string]bool{
	"EXPECT_CALL": true, "ON_CALL": true,
}

func dropMockExpectations(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	var kept []ts.Tag
	byRange := newDescIndex(root)
	for i, t := range tags {
		if !isCallTag(t.Kind) || !isMockExpectation(byRange, lang, src, t) {
			if kept != nil {
				kept = append(kept, t)
			}
			continue
		}
		if kept == nil {
			kept = append(make([]ts.Tag, 0, len(tags)), tags[:i]...)
		}
	}
	if kept == nil {
		return tags
	}
	return kept
}

// isMockExpectation reports whether the call a tag names is the method
// argument of a mock expectation macro.
func isMockExpectation(byRange *descIndex, lang *ts.Language, src []byte, t ts.Tag) bool {
	n := byRange.named(t.NameRange.StartByte, t.NameRange.EndByte)
	for i := 0; n != nil && n.Type(lang) != "call_expression" && i < 4; i++ {
		n = n.Parent()
	}
	if n == nil || n.Type(lang) != "call_expression" {
		return false
	}
	args := n.Parent()
	if args == nil || args.Type(lang) != "argument_list" {
		return false
	}
	outer := args.Parent()
	if outer == nil || outer.Type(lang) != "call_expression" {
		return false
	}
	fn := outer.ChildByFieldName("function", lang)
	return fn != nil && fn.Type(lang) == "identifier" && mockExpectationMacros[strings.TrimSpace(fn.Text(src))]
}
