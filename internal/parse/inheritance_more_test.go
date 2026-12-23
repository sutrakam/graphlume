package parse

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/langdetect"
)

// Supertype references for the languages that had none: Swift and Dart, and
// the other resolved-tier languages that write a supertype in the header of a
// type. The shared contract is pinned in inheritance_test.go; each case here
// pins what one query captures and what it must leave alone.

// parseDetected parses src as the language its name and content say it is, for
// the extensions more than one language uses (.m, .fs).
func parseDetected(t *testing.T, path, src string) *Result {
	t.Helper()
	det, err := langdetect.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	lang := det.Detect(path, []byte(src), nil).Language
	p := NewRegistry().ForLanguage(lang)
	if p == nil {
		t.Fatalf("no parser for %s (%q)", path, lang)
	}
	res, err := p.Parse(context.Background(), path, []byte(src))
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return res
}

func TestInheritanceReferencesSwiftAndDart(t *testing.T) {
	cases := []struct {
		name, file, src string
		want            []string
	}{
		{
			// A class lists its superclass first and protocols after it, and
			// nothing in the syntax says which the first one is: it is EXTENDS,
			// the rest IMPLEMENTS. A protocol extends the protocols it lists.
			name: "swift_class_and_protocol",
			file: "Shapes.swift",
			src: `protocol Shape: Drawable, Sendable {
  func area() -> Double
}
class Base {}
class Circle: Base, Shape {
  func area() -> Double { return 1 }
}
final class Box<T>: Container<T>, Mod.Proto {}
class Plain {}
`,
			want: []string{
				"EXTENDS:Drawable", "EXTENDS:Sendable",
				"EXTENDS:Base", "IMPLEMENTS:Shape",
				"EXTENDS:Container", "IMPLEMENTS:Proto",
			},
		},
		{
			// A struct, an enum, an actor and an extension can only conform to
			// protocols. An enum's raw type (String, Int) is not a protocol
			// and names nothing in the repository. A where clause is a
			// constraint on a type parameter, not a supertype.
			name: "swift_value_types_and_extensions",
			file: "Values.swift",
			src: `struct Point: Equatable, Hashable {}
enum Color: String, CaseIterable { case red }
enum Level: Int { case low }
actor Store: Sendable {}
extension Circle: CustomStringConvertible {}
extension Array: Shape where Element: Drawable {}
extension Plain {}
`,
			want: []string{
				"IMPLEMENTS:Equatable", "IMPLEMENTS:Hashable",
				"IMPLEMENTS:CaseIterable",
				"IMPLEMENTS:Sendable",
				"IMPLEMENTS:CustomStringConvertible",
				"IMPLEMENTS:Shape",
			},
		},
		{
			// extends is EXTENDS and implements IMPLEMENTS; a mixin applied
			// with "with" gives the class its members, as a superclass does,
			// and is EXTENDS. A qualified name arrives as its last segment and
			// a type argument is not a supertype.
			name: "dart_class",
			file: "shapes.dart",
			src: `abstract class Shape extends Base<int> with Loggable, Named implements Drawable, pkg.Sized {
  double area();
}
class Circle extends Shape {}
class Solo implements Drawable {}
class Mixed with Loggable {}
class Alias = Base with Loggable implements Drawable;
class Bare {}
`,
			want: []string{
				"EXTENDS:Base", "EXTENDS:Loggable", "EXTENDS:Named", "IMPLEMENTS:Drawable", "IMPLEMENTS:Sized",
				"EXTENDS:Shape",
				"IMPLEMENTS:Drawable",
				"EXTENDS:Loggable",
				"EXTENDS:Base", "EXTENDS:Loggable", "IMPLEMENTS:Drawable",
			},
		},
		{
			// A mixin's "on" types are what it may be applied to and whose
			// members it calls: EXTENDS. An enum and an extension type take
			// "implements" (and an enum "with"). The type an extension is "on"
			// is not a supertype.
			name: "dart_mixin_enum_extension_type",
			file: "kinds.dart",
			src: `mixin Loggable on Base, Other<int> implements Named {}
mixin class MC {}
enum Color implements Named { red, green }
enum Plain2 with Loggable { a }
extension type Meters(int value) implements int, Comparable<int> {}
extension Ext on Circle {}
typedef F = void Function();
`,
			want: []string{
				"EXTENDS:Base", "EXTENDS:Other", "IMPLEMENTS:Named",
				"IMPLEMENTS:Named",
				"EXTENDS:Loggable",
				"IMPLEMENTS:int", "IMPLEMENTS:Comparable",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkSupertypes(t, parseDetected(t, tc.file, tc.src), tc.want)
		})
	}
}

// checkSupertypes compares the supertype references of a file with want, as
// sets with counts: the order of two clauses on one line is the query's.
func checkSupertypes(t *testing.T, res *Result, want []string) {
	t.Helper()
	got := supertypeRefs(res)
	g, w := append([]string(nil), got...), append([]string(nil), want...)
	sort.Strings(g)
	sort.Strings(w)
	if strings.Join(g, " ") != strings.Join(w, " ") {
		t.Errorf("supertype references\n got  %v\n want %v", g, w)
	}
}
