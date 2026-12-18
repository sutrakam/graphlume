package parse

import (
	"sort"
	"strconv"
	"testing"
)

// Declarations that had no symbol, or one of the catch-all kind: enum members,
// constants and globals, C and C++ enums, unions and macros, C# fields and
// delegates, a Rust `mod name;`. Each case lists every symbol of its file, so
// what must not become a definition (a local, an include guard, a call) is
// pinned by the same list.
func TestEnumMembersConstantsAndTypesAreDefinitions(t *testing.T) {
	cases := []struct {
		name, file, src string
		want            []string
	}{
		{
			name: "csharp_fields_enum_members_delegates",
			file: "a.cs",
			src: `public delegate int Handler(int x);
public delegate T Make<T>();
public enum Level { Low, High = 2 }
public class Size {
  public const int Bits = 8, Bytes = 1;
  public static readonly Size MinValue = new Size();
  private int count;
  void M() { const int Local = 1; int loc = Bits; }
}
`,
			want: []string{
				"class Handler 1", "class Make 2", "class Level 3", "constant Low 3", "constant High 3",
				"class Size 4", "field Bits 5", "field Bytes 5", "field MinValue 6", "field count 7", "method M 8",
			},
		},
		{
			name: "rust_enum_variants_and_mod_declarations",
			file: "a.rs",
			src: `mod matcher;
pub mod inline_m { }
pub enum Mode { Short, Long(i32), Named { x: i32 } }
fn f() { let m = Mode::Short; }
`,
			want: []string{
				"package matcher 1", "package inline_m 2", "class Mode 3",
				"constant Short 3", "constant Long 3", "constant Named 3", "function f 4",
			},
		},
		{
			// An object-like macro with a value is a constant; one with none
			// (an include guard, a feature switch) names no value. A file-level
			// variable is a variable, const or not being the declaration's to
			// say; a prototype and an extern declaration define nothing.
			name: "c_macros_enums_unions_globals",
			file: "a.c",
			src: `#define LIMIT 64
#define GUARD_H
#define ADD(x) ((x)+1)
enum color { RED, GREEN = 2 };
union value { int a; float b; };
struct server_t server;
static const int max_k = 1;
int counter = 3, other;
extern int elsewhere;
int *ptr = 0;
int table[3];
int proto(int a);
void f(void) { int local = LIMIT; enum color c = RED; }
`,
			want: []string{
				"constant LIMIT 1", "function ADD 3", "class color 4", "constant RED 4", "constant GREEN 4",
				"class value 5", "variable server 6", "constant max_k 7", "variable counter 8", "variable other 8",
				"variable ptr 10", "variable table 11", "function f 13",
			},
		},
		{
			name: "cpp_macros_enumerators_unions_constants",
			file: "a.cc",
			src: `#define LIMIT 64
#define GUARD_H
#define ADD(x) ((x)+1)
namespace n {
enum Color { Red, Green };
enum class Mode { Fast };
union Value { int a; float b; };
const int kMax = 1;
constexpr int kMin = 2;
int counter = 3;
extern int elsewhere;
int proto(int a);
void f() { int local = kMax; }
}
`,
			want: []string{
				"constant LIMIT 1", "function ADD 3", "package n 4", "class Color 5", "constant Red 5", "constant Green 5",
				"class Mode 6", "constant Fast 6", "class Value 7", "constant kMax 8", "constant kMin 9",
				"function f 13",
			},
		},
		{
			name: "java_enum_constants",
			file: "Level.java",
			src: `enum Level {
  LOW,
  HIGH(2) { void x() {} };
  void m() {}
}
`,
			want: []string{"class Level 1", "constant LOW 2", "constant HIGH 3", "method x 3", "method m 4"},
		},
		{
			name: "typescript_enum_members",
			file: "a.ts",
			src: `export enum Level { Low, High = 2, "quoted" = 3 }
const enum Flag { On = 1 }
`,
			want: []string{"class Level 1", "constant Low 1", "constant High 1", "class Flag 2", "constant On 2"},
		},
		{
			name: "kotlin_enum_entries",
			file: "a.kt",
			src: `enum class Level {
  LOW, HIGH;
  fun m() {}
}
`,
			want: []string{"class Level 1", "constant LOW 2", "constant HIGH 2", "function m 3"},
		},
		{
			name: "php_enum_cases",
			file: "a.php",
			src: `<?php
enum Level: string {
  case Low = 'l';
  case High = 'h';
  public function m() {}
}
`,
			want: []string{"class Level 2", "constant Low 3", "constant High 4", "method m 5"},
		},
		{
			name: "scala_enum_cases",
			file: "a.scala",
			src: `enum Level {
  case Low, High
  case Custom(x: Int)
}
`,
			want: []string{"class Level 1", "constant Low 2", "constant High 2", "constant Custom 3"},
		},
		{
			// A name written in backticks to use a keyword is that name.
			name: "swift_backticked_names",
			file: "a.swift",
			src:  "struct S {\n  static let `default` = 1\n  func `repeat`() {}\n}\n",
			want: []string{"class S 1", "field default 2", "method repeat 3"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := parseDetected(t, tc.file, tc.src)
			var got []string
			for _, s := range res.Symbols {
				got = append(got, string(s.Kind)+" "+s.Name+" "+strconv.Itoa(s.Range.Start.Line))
			}
			want := append([]string(nil), tc.want...)
			sort.Strings(got)
			sort.Strings(want)
			wantList(t, "symbols", got, want)
		})
	}
}

// A member of a Dart extension type is qualified by it, as a member of a class
// is: without the container, the same member name in two extension types of
// one file was one name.
func TestDartExtensionTypeMembersAreQualified(t *testing.T) {
	res := parse(t, "a.dart", `extension type Meters(int v) {
  int get twice => v * 2;
  void show() {}
}
extension type Feet(int v) {
  void show() {}
}
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, s.Name+"="+s.FQN)
	}
	wantList(t, "qualified names", got, []string{
		"Meters=", "twice=a.dart:Meters.twice", "show=a.dart:Meters.show",
		"Feet=", "show=a.dart:Feet.show",
	})
}

// A mixin's members are named under it, as a class's are.
func TestDartMixinMembersAreQualified(t *testing.T) {
	res := parse(t, "a.dart", `mixin Walker on Animal {
  int steps = 0;
  void walk() {}
}
class Animal {
  void walk() {}
}
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, s.Name+"="+s.FQN)
	}
	wantList(t, "qualified names", got, []string{
		"Walker=", "steps=a.dart:Walker.steps", "walk=a.dart:Walker.walk",
		"Animal=", "walk=a.dart:Animal.walk",
	})
}

// `\. file` sources a file exactly as `. file` and `source file` do. Each
// path is recorded against the script's directory and against the root.
func TestBashBackslashDotIsAnImport(t *testing.T) {
	res := parse(t, "test/run.sh", "\\. ../nvm.sh\nsource ./lib.sh\n. ./util.sh\nf() { :; }\n")
	var got []string
	for _, imp := range res.Imports {
		got = append(got, imp.Path)
	}
	sort.Strings(got)
	wantList(t, "imports", got, []string{"lib", "nvm", "test/lib", "test/util", "util"})
}

// A type declared inside a Zig function body is a class with its members; the
// function's other locals are not recorded.
func TestZigFunctionLocalTypes(t *testing.T) {
	res := parse(t, "a.zig", `fn make() void {
    const Local = struct {
        y: i32,
        fn twice(self: Local) i32 { return self.y * 2; }
    };
    const E = enum { a, b };
    const l = Local{ .y = 1 };
    _ = l.twice();
}
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, string(s.Kind)+" "+s.Name)
	}
	wantList(t, "symbols", got, []string{"function make", "class Local", "field y", "method twice", "class E", "constant a", "constant b"})
}

// A module function assigned inside a file-level do or if block, or under a
// string key, is a function; the same assignment inside a function body
// assigns to a field that exists and declares nothing.
func TestLuaFileLevelFieldFunctions(t *testing.T) {
	res := parse(t, "m.lua", `local M = {}
do
  M.c = function() end
end
if jit then
  M.d = function() end
elseif ffi then
  M.e = function() end
else
  if x then M.f = function() end end
end
M["g"] = function() end
function M.setup(self)
  if self then
    self.callback = function() end
  end
end
return M
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, string(s.Kind)+" "+s.Name)
	}
	wantList(t, "symbols", got, []string{"variable M", "function c", "function d", "function e", "function f", "function g", "function setup"})
}
