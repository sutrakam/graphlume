package model

import "testing"

func TestSwiftSelectorOfSignature(t *testing.T) {
	for sig, want := range map[string]string{
		"@objc(pay:note:) func pay(_ a: Int, tip: Int)":                                 "pay:note:",
		"public @objc (pay: note:) func pay(_ a: Int, tip: Int)":                        "pay:note:",
		`@available(*, message: "x) @objc(a:)") /* @objc(b:) */ @objc(c:) init(d: Int)`: "c:",
		"@objc func pay(_ a: Int)":                                                      "",
		"@objc init(a: Int)":                                                            "",
		"@objc public func pay(_ a: Int)":                                               "",
		"/* @objc(a:) */ func pay(_ a: Int)":                                            "",
		`@available(*, message: "@objc(a:)") func pay(_ a: Int)`:                        "",
		`func pay(_ a: String = "@objc(a:)")`:                                           "",
		"func pay(_ a: Int /* @objc(a:) */)":                                            "",
		"@objc(pay:":                                                                    "",
		"":                                                                              "",
	} {
		if got := SwiftSelectorOfSignature(sig); got != want {
			t.Errorf("selector of %q = %q, want %q", sig, got, want)
		}
	}
}

// The attribute goes in front, once, and leaves the labels and the types to be
// read as before, shown by the signature or appended to it.
func TestWithSwiftSelector(t *testing.T) {
	for _, c := range []struct{ sig, name, selector, want string }{
		{"func pay(_ a: Int, done: () -> Void)", "pay", "pay:note:", "@objc(pay:note:) func pay(_ a: Int, done: () -> Void)"},
		{"override init<T>(cart: T, done: () -> Void)", "init", "initWithCart:owner:", "@objc(initWithCart:owner:) override init<T>(cart: T, done: () -> Void)"},
		{"@objc(a:b:) func pay(_ a: Int)", "pay", "a:b:", "@objc(a:b:) func pay(_ a: Int)"},
		{"func pay(_ a: Int)", "pay", "", "func pay(_ a: Int)"},
		{WithSwiftLabels("func pay(_ a: Int, b", "pay", "(_:b?:)", "-:&:"), "pay", "pay:note:",
			"@objc(pay:note:) func pay(_ a: Int, b /* labels(_:b?:) types(-:&:) */"},
	} {
		got := WithSwiftSelector(c.sig, c.selector)
		if got != c.want {
			t.Errorf("%q with %q = %q, want %q", c.sig, c.selector, got, c.want)
		}
		if l, w := SwiftLabelsOfSignature(got, c.name), SwiftLabelsOfSignature(c.sig, c.name); l != w || l == "" {
			t.Errorf("labels of %q = %q, without the attribute %q", got, l, w)
		}
		if ty, w := SwiftTypesOfSignature(got, c.name), SwiftTypesOfSignature(c.sig, c.name); ty != w || ty == "" {
			t.Errorf("types of %q = %q, without the attribute %q", got, ty, w)
		}
	}
	// A keyword inside an attribute is not the declaration's.
	const sig = `@available(*, message: "use init(x:) or func f(y: Int)") init(z: Int)`
	if got := SwiftLabelsOfSignature(sig, "init"); got != "(z:)" {
		t.Errorf("labels of %q = %q", sig, got)
	}
}
