package parse

import "strings"

// Supertype queries for Swift and Dart. They are added to inheritanceQueries
// and so ride in the tags query under the same rule as the others: a pattern
// the grammar rejects costs the language its supertype edges and nothing else
// (see newGenericParser).

// swiftRawTypes are the types an enum may name as its raw type. They stand in
// the same list as the protocols it conforms to, are not protocols, and are
// never declared by a repository.
const swiftRawTypes = `"String" "Character" "Int" "Int8" "Int16" "Int32" "Int64" "UInt" "UInt8" "UInt16" "UInt32" "UInt64" "Float" "Double"`

func init() {
	// Swift writes every supertype in one list after the colon:
	//
	//	class Circle: Base, Shape        (inheritance_specifier (user_type (type_identifier)))
	//	class Box<T>: Container<T>       (user_type (type_identifier) (type_arguments))
	//	class A: Mod.Proto               (user_type (type_identifier) (type_identifier))
	//
	// A protocol extends the protocols it lists. A struct, an enum, an actor
	// and an extension can only conform to protocols, so theirs are IMPLEMENTS.
	// In a class list nothing in the syntax tells a superclass from a protocol,
	// but the language requires the superclass to be written first: the first
	// entry is EXTENDS and the others IMPLEMENTS. The limitation is a class
	// with no superclass, whose first protocol is recorded as EXTENDS; both
	// kinds are followed together when a call is bound through the ancestry,
	// so the label is wrong there and the answer is not.
	//
	// A qualified name is captured by its last segment and a generic one by the
	// name before its arguments. `where Element: Shape` is a type_constraints
	// node, not an inheritance_specifier, and is not read.
	one := func(head, kind, pred string) string {
		var b strings.Builder
		for _, name := range []string{
			"(type_identifier) @name @" + kind + " .",
			"(type_identifier) @name @" + kind + " . (type_arguments) .",
		} {
			b.WriteString("(" + head + " (inheritance_specifier (user_type " + name + "))" + pred + ")\n")
		}
		return b.String()
	}
	inheritanceQueries["swift"] = one(`protocol_declaration`, "reference.extends", "") +
		one(`class_declaration "class" ":" .`, "reference.extends", "") +
		one(`class_declaration "class" "," .`, "reference.implementation", "") +
		one(`class_declaration ["struct" "actor" "extension"]`, "reference.implementation", "") +
		one(`class_declaration "enum"`, "reference.implementation", " (#not-any-of? @name "+swiftRawTypes+")")

	// Dart writes its supertype clauses as flat lists of type_identifier
	// nodes, with no node around one type:
	//
	//	class A extends B<int> with M, N implements I, pkg.J
	//	  (superclass "extends" (type_identifier) (type_arguments)
	//	     (mixins "with" (type_identifier) "," (type_identifier)))
	//	  (interfaces "implements" (type_identifier) "," (type_identifier) "." (type_identifier))
	//	mixin M on B, C implements I    the "on" types are children of mixin_declaration
	//	class A = B with M;             (mixin_application (type_identifier) (mixins ...))
	//
	// A type is therefore taken by what follows it: a comma, its type
	// arguments, the next clause, or nothing. `pkg` in `pkg.J` is followed by
	// a dot and is not taken, so a qualified name arrives as its last segment.
	//
	// extends, and the "on" types of a mixin, are EXTENDS. implements is
	// IMPLEMENTS. A mixin applied with "with" gives the class its members as a
	// superclass does, and is EXTENDS (reference.inherit, as a PHP trait is).
	// The type an extension is "on" is the type it adds to, not a supertype.
	list := func(parent, kind string, after ...string) string {
		var b strings.Builder
		for _, next := range append([]string{`","`, "(type_arguments)", ""}, after...) {
			b.WriteString("(" + parent + " (type_identifier) @name @" + kind + " . " + next + ")\n")
		}
		return b.String()
	}
	inheritanceQueries["dart"] = list("superclass", "reference.extends", "(mixins)") +
		list("mixins", "reference.inherit") +
		list("interfaces", "reference.implementation") +
		list("mixin_declaration", "reference.extends", "(interfaces)", "(class_body)") +
		list("mixin_application", "reference.extends", "(mixins)")
}
