package parse

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestRustItemsInsideMacros: what a macro's token tree defines is in the
// index, with its whole range; what only looks like a definition is not.
func TestRustItemsInsideMacros(t *testing.T) {
	res := parse(t, "src/a.rs", `proptest! {
    #![proptest_config(cfg())]
    #[test]
    fn any_bytes(b in any::<u8>()) {
        let f: fn(u8) -> u8 = id;
        check(b);
    }
}
prop_compose! { fn body()(x in 0..9) -> Body { Body(x) } }
job! {
    pub(crate) struct Input { a: u8 }
    pub enum Way<T> { In(T) }
}
macro_rules! kinds {
    (fn left() $name:ident) => {
        pub enum Purpose { A }
        pub struct $name(u8);
        impl Purpose {
            pub const fn small(self) -> u8 { 1 }
        }
        impl<T> fmt::Display for Purpose where T: Fn() {
            fn fmt(&self) -> R { ok() }
        }
        impl $name {
            fn word(self) -> u8 { 2 }
        }
        trait Speak: Sized { fn say(&self); }
        fn $name() {}
    };
}
fn gen() { quote! { fn elsewhere() {} } }
macro_rules! outer { () => { quote! { struct Elsewhere; } } }
struct Plain { a: u8 }
enum Choice { A }
bitflags! { pub struct Flags: u32 { const A = 1; } }
`)
	var got []string
	for _, s := range res.Symbols {
		name := strings.TrimPrefix(s.FQN, "src/a.rs:")
		if name == "" {
			name = s.Name
		}
		got = append(got, fmt.Sprintf("%s %s %d-%d", s.Kind, name, s.Range.Start.Line, s.Range.End.Line))
	}
	for _, w := range []string{
		"function any_bytes 4-7",
		"function body 9-9",
		"class Input 11-11",
		"class Way 12-12",
		"class Purpose 16-16",
		"method Purpose.small 19-19",
		"method Purpose.fmt 22-22",
		"method word 25-25",
		"interface Speak 27-27",
		"method Speak.say 27-27",
		"class Plain 33-33",
		"class Choice 34-34",
		"class Flags 35-35",
	} {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q", w)
		}
	}
	for _, s := range res.Symbols {
		if s.Name == "elsewhere" || s.Name == "Elsewhere" || s.Name == "left" || s.Name == "name" || s.Name == "$name" {
			t.Errorf("%s %s is not defined here", s.Kind, s.Name)
		}
	}
	if t.Failed() {
		for _, g := range got {
			t.Log(g)
		}
	}
}
