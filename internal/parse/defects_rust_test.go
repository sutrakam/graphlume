package parse

import (
	"strings"
	"testing"
)

func TestRustMacroInvocationsAreNotCalls(t *testing.T) {
	res := parse(t, "a.rs", `macro_rules! print_error { () => {}; }
fn format() {}
fn main() {
    let v = vec![1];
    let s = format!("{}", 1);
    format();
    print_error!("x");
    std::println!("y");
    obj.format();
}
`)
	wantList(t, "references", refRows(res), []string{
		"reference.call format recv=/bare args=0",
		"reference.call format recv=obj/name args=0",
		"reference.call.macro format recv=/bare args=?",
		"reference.call.macro print_error recv=/bare args=?",
		"reference.call.macro println recv=std/scope args=?",
		"reference.call.macro vec recv=/bare args=?",
	})
}

// A macro_rules! definition is a function by kind, so that a lookup of a
// function by name finds it, and a macro by its qualified name, which is what
// the resolver tells it from an `fn` by (internal/resolve/infer/macro.go).
func TestRustMacroDefinitionIsMarkedByItsQualifiedName(t *testing.T) {
	res := parse(t, "src/a.rs", `macro_rules! print_error { () => {}; }
fn print_error() {}
mod m {
    macro_rules! inner { () => {}; }
}
fn f() {
    macro_rules! local { () => {}; }
}
`)
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.FQN] = string(s.Kind)
	}
	if got["src/a.rs:print_error!"] != "function" {
		t.Errorf("the macro has kind %q, want function; all: %v", got["src/a.rs:print_error!"], got)
	}
	bare := 0
	for _, s := range res.Symbols {
		if s.Name == "print_error" && !strings.HasSuffix(s.FQN, "!") {
			bare++
		}
	}
	if bare != 1 {
		t.Errorf("%d definitions of print_error without the marker, want the one fn; all: %v", bare, got)
	}
	for _, s := range res.Symbols {
		if (s.Name == "inner" || s.Name == "local") && !strings.HasSuffix(s.FQN, "!") {
			t.Errorf("macro %s has qualified name %q, want it to end in !", s.Name, s.FQN)
		}
	}
}

// A struct literal builds a value of the struct it names, as `Slim(b)` does
// for a tuple struct, so it is recorded the same way; the resolver reads a
// call that binds to a struct as an instantiation. `Self { .. }` names no
// struct and is not recorded.
func TestRustStructLiteralIsAConstruction(t *testing.T) {
	res := parse(t, "a.rs", `struct Named { a: u8 }
fn f(b: u8) {
    let n = Named { a: b };
    let m = m::Named { a: b };
}
impl Named {
    fn g() -> Self { Self { a: 1 } }
}
`)
	wantList(t, "references", refRows(res), []string{
		"reference.call Named recv=/bare args=?",
		"reference.call Named recv=m/scope args=?",
	})
}

// A call that names its type arguments (`f::<T>()`, `x.m::<T>()`,
// `Type::f::<T>()`) is a call of f and m and f: the grammar wraps the callee in
// a generic_function, which the plain call patterns do not enter.
func TestRustCallWithTypeArgumentsIsACall(t *testing.T) {
	res := parse(t, "a.rs", `fn run(it: Items, p: Parser) {
    assert_all::<Foo>();
    it.collect::<Vec<u8>>();
    Parser::parse::<u8>("x");
    p.plain();
}
`)
	wantList(t, "references", refRows(res), []string{
		"reference.call assert_all recv=/bare args=0",
		"reference.call collect recv=Items/type args=0",
		"reference.call parse recv=Parser/scope args=1",
		"reference.call plain recv=Parser/type args=0",
	})
}
