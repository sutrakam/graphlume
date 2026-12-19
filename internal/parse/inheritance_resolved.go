package parse

// Supertype queries for the resolved-tier languages that write a supertype in
// the header of a type and had no query: without one, no EXTENDS or IMPLEMENTS
// edge existed for them at all. Each entry rides in the tags query under the
// same rule as the others (see inheritanceQueries): a pattern the grammar
// rejects costs the language these edges and nothing else.
//
// The kind follows what the language says. Where one list holds a base class
// and interfaces and the syntax does not tell them apart (D, PowerShell,
// HLSL), every entry is EXTENDS, as in C++.
func init() {
	// CUDA and HLSL are read by grammars that extend C++'s, and a base clause
	// is the node it is there. Only the base clause is taken: C++'s alias
	// patterns answer a googletest idiom neither has.
	const baseClause = `
(base_class_clause (type_identifier) @name @reference.extends)
(base_class_clause (template_type . (type_identifier) @name @reference.extends))
(base_class_clause (qualified_identifier . (namespace_identifier) (type_identifier) @name @reference.extends .))
(base_class_clause (qualified_identifier . (namespace_identifier) (template_type . (type_identifier) @name @reference.extends) .))
`
	inheritanceQueries["cuda"] = baseClause
	inheritanceQueries["hlsl"] = baseClause

	// Crystal: `class A < B` and `struct A < B` put the superclass after the
	// name as a second constant; `include M` and `extend M` in a type's body
	// mix a module in, which is IMPLEMENTS as in Ruby. A qualified or generic
	// superclass (`Ns::Base(T)`) is one node whose text is the whole path, and
	// a path is not a symbol's name, so it is left out, not guessed.
	inheritanceQueries["crystal"] = `
(class_def (constant) (constant) @name @reference.extends (#not-match? @name "::"))
(struct_def (constant) (constant) @name @reference.extends (#not-match? @name "::"))
(class_def (call (identifier) @_k (argument_list (constant) @name @reference.implementation)) (#any-of? @_k "include" "extend") (#not-match? @name "::"))
(struct_def (call (identifier) @_k (argument_list (constant) @name @reference.implementation)) (#any-of? @_k "include" "extend") (#not-match? @name "::"))
(module_def (call (identifier) @_k (argument_list (constant) @name @reference.implementation)) (#any-of? @_k "include" "extend") (#not-match? @name "::"))
`

	// D: `class C : Base, I` and `interface I : J`. A qualified base is a run
	// of identifiers, the last being the type; an instantiated template
	// (`Base!T`) is its name.
	inheritanceQueries["d"] = `
(base_class (identifier) @name @reference.extends .)
(base_class (template_instance . (identifier) @name @reference.extends) .)
`

	// Fortran: `type, extends(base) :: derived`.
	inheritanceQueries["fortran"] = `
(derived_type_statement (base_type_specifier (identifier) @name @reference.extends))
`

	// F#: `inherit Base()` in a class, or `inherit IBase` in an interface, is
	// EXTENDS; `interface IFoo with` is IMPLEMENTS. A qualified name is a
	// long_identifier, taken by its last segment.
	inheritanceQueries["fsharp"] = `
(class_inherits_decl (simple_type (long_identifier (identifier) @name @reference.extends .)))
(interface_implementation (simple_type (long_identifier (identifier) @name @reference.implementation .)))
`

	// GDScript: `extends Base`, for the script or for an inner class. A script
	// extended by its path (`extends "res://base.gd"`) names a file and is the
	// import's to record (lang_gdscript.go).
	inheritanceQueries["gdscript"] = `
(extends_statement (type (identifier) @name @reference.extends))
`

	// GraphQL: `type A implements I & J`, `interface A implements I`, and the
	// same clause on an `extend type`. The list nests, one level per `&`.
	inheritanceQueries["graphql"] = `
(implements_interfaces (named_type (name) @name @reference.implementation))
`

	// Julia: `<:` in the head of an abstract type or a struct. Only the right
	// operand of the head's own `<:` is read, so the bound of a type parameter
	// (`struct P{T<:Real}`) and a `<:` in an expression are not.
	inheritanceQueries["julia"] = `
(type_head (binary_expression (operator) . (identifier) @name @reference.extends))
(type_head (binary_expression (operator) . (parametrized_type_expression . (identifier) @name @reference.extends)))
(type_head (binary_expression (operator) . (field_expression (identifier) @name @reference.extends .)))
(type_head (binary_expression (operator) . (parametrized_type_expression . (field_expression (identifier) @name @reference.extends .))))
`

	// MATLAB: `classdef A < B & pkg.C`.
	inheritanceQueries["matlab"] = `
(class_definition (superclasses (property_name (identifier) @name @reference.extends .)))
`

	// Objective-C: the superclass is read with the definitions
	// (lang_objc.go). The protocols a class or a category adopts are written
	// in angle brackets and are IMPLEMENTS; a protocol extends those it lists.
	// The grammar reads the adopted list as the node it gives generic
	// arguments, so only an entry that is a bare name is taken:
	// `NSArray<Foo *>` holds a pointer and is not a protocol.
	inheritanceQueries["objc"] = `
(class_interface (parameterized_arguments (type_name . (type_identifier) @name @reference.implementation .)))
(protocol_declaration (protocol_reference_list (identifier) @name @reference.extends))
`

	// OCaml: `inherit base` in a class and in a class type. An applied or
	// instantiated class (`inherit [int] M.gen 1`) is its class name.
	inheritanceQueries["ocaml"] = `
(inheritance_definition (class_path (class_name) @name @reference.inherit .))
(inheritance_definition (class_application (class_path (class_name) @name @reference.inherit .)))
(inheritance_definition (class_application (instantiated_class (class_path (class_name) @name @reference.inherit .))))
(inheritance_definition (instantiated_class (class_path (class_name) @name @reference.inherit .)))
(inheritance_specification (class_type_path (class_type_name) @name @reference.inherit .))
`

	// PowerShell: `class A : Base, IFoo`. The class's name and its bases are
	// the simple_name children of the statement; the first is the name.
	inheritanceQueries["powershell"] = `
(class_statement . (simple_name) (simple_name) @name @reference.extends)
`

	// Elixir: `@behaviour Mod`, and `defimpl Proto, for: T`, which implements
	// the protocol it names. A module is named by its whole dotted alias, which
	// is how its definition is recorded.
	inheritanceQueries["elixir"] = `
(unary_operator (call (identifier) @_k (arguments (alias) @name @reference.implementation)) (#eq? @_k "behaviour"))
(call (identifier) @_k (arguments . (alias) @name @reference.implementation) (#eq? @_k "defimpl"))
`

	// R: an S4 class names its parents in `contains`, one string or a c() of
	// them (`setClass("D", contains = c("A", "B"))`), and an R6 class its
	// parent generator in `inherit` (`R6Class("Dog", inherit = Animal)`).
	// The reference sits inside the call that defines the class.
	inheritanceQueries["r"] = `
(call function: (identifier) @_c arguments: (arguments (argument (identifier) @_k (string (string_content) @name @reference.extends)))
  (#any-of? @_c "setClass" "setRefClass") (#eq? @_k "contains"))
(call function: (identifier) @_c arguments: (arguments (argument (identifier) @_k (call function: (identifier) @_v arguments: (arguments (argument (string (string_content) @name @reference.extends))))))
  (#any-of? @_c "setClass" "setRefClass") (#eq? @_k "contains") (#eq? @_v "c"))
(call function: [(identifier) @_c (namespace_operator (identifier) (identifier) @_c)] arguments: (arguments (argument (identifier) @_k (identifier) @name @reference.extends))
  (#eq? @_c "R6Class") (#eq? @_k "inherit"))
`

	// Clojure: a record or a type lists the protocols and interfaces it
	// implements after its fields (`(defrecord Person [name] Greet (hello
	// [this] name))`): each bare symbol after the field vector. The reference
	// sits inside the form that defines the record.
	inheritanceQueries["clojure"] = `
(list_lit . (sym_lit (sym_name) @_k) . (sym_lit) . (vec_lit) (sym_lit (sym_name) @name @reference.implementation)
  (#any-of? @_k "defrecord" "deftype"))
`

	// Haskell: the context of a class declaration names its superclasses
	// (`class (Eq a, Show a) => Ord a`). An instance's context constrains a
	// type variable and is not a supertype; the instance itself, `instance Show2
	// T`, says that T implements the class, and is recorded as a reference
	// declared for T. An instance for a type the repository cannot name (`[a]`,
	// `Maybe a`) has no type to start from.
	inheritanceQueries["haskell"] = `
(class (context (apply . (name) @name @reference.extends)))
(class (context (tuple (apply . (name) @name @reference.extends))))
(class (context (parens (apply . (name) @name @reference.extends))))
(instance (name) @name @reference.implementation (type_patterns . (name) @implementer))
`
}
