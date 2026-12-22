package model

import (
	"strings"
	"testing"
)

func TestSwiftLabelsOfSignature(t *testing.T) {
	for _, c := range []struct{ sig, name, want string }{
		{"func write<U>(_ closure: (inout Int, Int) -> U) -> U", "write", "(_:)"},
		{"func write(to url: URL)", "write", "(to:)"},
		{"public func f(x: Int = g(1, 2), y: [String: Int], z: Int...) async", "f", "(x?:y:z*:)"},
		{"init?<T: P>(`in` x: T, s: String = \"a,)b\")", "init", "(in:s?:)"},
		{"func f()", "f", "()"},
		{"func f(m: Dictionary<String, Int>, n: Int)", "f", "(m:n:)"},
		{"func f(a: Int, b:", "f", ""},
		{"func f(@V a: Int)", "f", ""},
		{"func f(a: Int, b: /* labels(a:b?:) */", "f", "(a:b?:)"},
		{"func other(a: Int)", "f", ""},
	} {
		if got := SwiftLabelsOfSignature(c.sig, c.name); got != c.want {
			t.Errorf("labels of %q = %q, want %q", c.sig, got, c.want)
		}
	}
	const cut = "func f(a: Int, b:"
	if got := SwiftLabelsOfSignature(WithSwiftLabels(cut, "f", "(a:b?:)", "-:&:"), "f"); got != "(a:b?:)" {
		t.Errorf("labels appended to a cut signature read back as %q", got)
	}
	if got := WithSwiftLabels("func f(a: Int)", "f", "(a:)", "-:"); got != "func f(a: Int)" {
		t.Errorf("a signature that shows its labels was changed: %q", got)
	}
}

func TestSwiftLabelsMatch(t *testing.T) {
	for _, c := range []struct {
		args, trailing, decl string
		want                 bool
	}{
		{"_", "", "(_:)", true},
		{"_", "", "(to:)", false},
		{"to", "", "(to:)", true},
		{"", "", "()", true},
		{"", "", "(a?:b*:)", true},
		{"", "", "(a:)", false},
		{"a b", "", "(a:b:)", true},
		{"b a", "", "(a:b:)", false},
		{"a c", "", "(a:b?:c:)", true},
		{"a c", "", "(a:b:c:)", false},
		{"_ _ _ sep", "", "(_*:sep?:)", true},
		{"xs _ _", "", "(xs*:)", true},
		{"_ _", "", "(_:sep?:)", false},
		{"", "_", "(body:)", true},
		{"a", "_", "(a:opts?:body:)", true},
		{"a", "_", "(a:)", false},
		{"a", "_ onFail", "(a:body:onFail:)", true},
		{"a", "_ onFail", "(a:body:done:)", false},
		{"_", "_", "(_*:body:)", true},
	} {
		call := SwiftCallLabels(strings.Fields(c.args), strings.Fields(c.trailing))
		if got := SwiftLabelsMatch(call, c.decl); got != c.want {
			t.Errorf("%s fits %s = %v, want %v", call, c.decl, got, c.want)
		}
	}
}
