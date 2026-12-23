package model

import (
	"strings"
	"testing"
)

func TestSwiftParamTypes(t *testing.T) {
	for typ, want := range map[string]string{
		"() -> Void":                             "&",
		" @escaping (Int) async throws -> [Int]": "&",
		"(@Sendable (Int) -> Void)? = nil":       "&",
		"((Int) -> Void)!":                       "&",
		"@convention(c) (Int) -> Void":           "&",
		"@MainActor @Sendable () -> Void":        "&",
		"Optional<() -> Void>":                   "&",
		"(Int) -> Void = { _ in }":               "&",
		"@autoclosure () -> Bool":                "-",
		"@escaping @autoclosure () -> Bool":      "-",
		"inout Handler":                          "-",
		"Int":                                    "-",
		"String? = nil":                          "-",
		"[() -> Void]":                           "-",
		"[String: () -> Void]":                   "-",
		"(Int, () -> Void)":                      "-",
		"any A & B":                              "-",
		"Dictionary<String, () -> Void>":         "-",
		"URL":                                    "URL",
		"Outer.Handler?":                         "Handler",
		"Handler<Int> = .none":                   "Handler",
		"some View":                              "View",
		"Box<() -> Void>":                        "Box",
		"":                                       "?",
	} {
		if got := SwiftParamTypes([]string{typ}); got != want+":" {
			t.Errorf("%q reads %q, want %q", typ, got, want+":")
		}
	}
	const sig = "func f(_ a: Int, done: @escaping (Int, String) -> Void = { _, _ in }, h: Handler)"
	if got := SwiftTypesOfSignature(sig, "f"); got != "-:&:Handler:" {
		t.Errorf("types of %q = %q", sig, got)
	}
	cut := WithSwiftLabels("func f(a: Int, b:", "f", "(a:b?:)", "-:&:")
	if got := SwiftTypesOfSignature(cut, "f"); got != "-:&:" {
		t.Errorf("types appended to a cut signature read back as %q", got)
	}
	// Written before types were: the labels stand and the types are unknown.
	if got := SwiftTypesOfSignature("func f(a: Int, b: /* labels(a:b?:) */", "f"); got != "" {
		t.Errorf("types of a signature with labels alone = %q", got)
	}
}

func TestSwiftParamsHold(t *testing.T) {
	aliases := SwiftFunctionAliases(map[string][]string{
		"Handler": {"typealias Handler = (Int) -> Void"},
		"Chained": {"public typealias Chained = Lib.Handler"},
		"Ident":   {"typealias Ident = String"},
		"Loop":    {"typealias Loop = Loop"},
		"Cut":     {"typealias Cut"},
		"Element": {"associatedtype Element"},
	})
	if got := SwiftParamsHold("&:-:?:Handler:Chained:Ident:Loop:Cut:Element:URL:", aliases); got != "f-fff--f--" {
		t.Errorf("holds %q", got)
	}
	if SwiftTypesNameOne("&:-:?:") || !SwiftTypesNameOne("-:URL:") {
		t.Error("SwiftTypesNameOne")
	}
}

func TestSwiftClosuresFit(t *testing.T) {
	for _, c := range []struct {
		args, trailing, decl, holds string
		want                        bool
	}{
		{"", "_", "(_:)", "f", true},
		{"", "_", "(to:)", "-", false},
		{"to", "", "(to:)", "-", true},
		{"a", "_", "(a:opts?:body:)", "--f", true},
		{"a", "_", "(a:opts?:body?:)", "-f-", true},
		{"a", "_", "(a:opts?:)", "f-", false},
		{"a", "_ onFail", "(a:body:onFail:)", "-ff", true},
		{"a", "_ onFail", "(a:body:onFail:)", "-f-", false},
		{"", "_", "(to:)", "", true}, // not known
	} {
		call := SwiftCallLabels(strings.Fields(c.args), strings.Fields(c.trailing))
		if got := SwiftClosuresFit(call, c.decl, c.holds); got != c.want {
			t.Errorf("%s fits %s %s = %v, want %v", call, c.decl, c.holds, got, c.want)
		}
	}
}
