package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Rust. The struct, enum, trait and const patterns are in the supplement
// (queries.go); this registers the rest and replaces the inferred query, whose
// macro pattern cannot be told apart from a call.
//
// # Definitions
//
//	fn, a method, a trait's fn signature   function
//	struct / enum / trait / const          as before
//	static X: T = v                        constant
//	static mut X: T = v                    variable
//	type Alias = T                         type_alias
//	type Item = T  (in an impl)            type_alias, owned by the impl's type
//	type Item;     (in a trait)            type_alias, owned by the trait
//	mod inline { ... }                     package
//	macro_rules! name { ... }              function, qualified name ends in !
//
// `mod external;` declares a file, not a module body, and defines nothing here;
// the file it names is indexed as itself. A static is a constant unless it is
// mut, as in the language; a macro_rules! is a function because it is invoked
// by name and defines a name nothing else does, like a function-like macro in C.
//
// # A macro definition is a function whose qualified name ends in `!`
//
// The symbol's kind stays `function`: every tool that asks for "the function or
// method of this name" (callers, callees, impact, dead code) keeps finding a
// macro by its bare name, and nothing that prints a kind learns a new word. What
// marks it is its qualified name, `src/error.rs:print_error!`, which is how the
// language writes it. The resolver (internal/resolve/infer/macro.go) reads the
// suffix: a `.macro` reference binds only to such a symbol, and a call that is
// not a macro invocation never does.
const (
	// macroDefinitionTag is the query capture of a macro_rules! definition.
	macroDefinitionTag = "definition.function.macro"
	// macroFQNMarker ends the qualified name of a macro definition. No Rust
	// identifier ends in it.
	macroFQNMarker = "!"
)

// # A call with explicit type arguments is a call
//
// `assert_all::<FindIter<DFA>>()`, `iter.collect::<Vec<_>>()` and
// `Parser::parse::<u8>(s)` have a `generic_function` where a plain call has an
// identifier, so the three call patterns did not see them and the name was
// never a reference.
//
// # Macro invocations are not calls
//
// `format!(..)`, `vec![..]`, `print_error!(..)` and `std::println!(..)` are
// recorded with the kind reference.call.macro, named after the macro (without
// the `!`), and a path in front of it is the receiver, as for a call. Until now
// they were reference.call, and a macro of the same name as a function bound to
// that function: a macro and a function of one name are different things in
// separate namespaces. A consumer that counts calls by the prefix
// "reference.call" still counts them; one that must not bind them to functions
// tests for the suffix ".macro". A reference to a macro_rules! macro defined in
// the repository can be bound to the macro_rules! symbol of that name.
func init() {
	registerDefinitions("rust", `
(function_item (identifier) @name) @definition.function
(function_signature_item (identifier) @name) @definition.function
(static_item name: (identifier) @name) @definition.constant
(type_item name: (type_identifier) @name) @definition.type_alias
(associated_type name: (type_identifier) @name) @definition.type_alias
(mod_item name: (identifier) @name body: (declaration_list)) @definition.module
(macro_definition name: (identifier) @name) @definition.function.macro

(call_expression (identifier) @name) @reference.call
(call_expression (field_expression (field_identifier) @name)) @reference.call
(call_expression (scoped_identifier (identifier) @name)) @reference.call
(call_expression (generic_function (identifier) @name)) @reference.call
(call_expression (generic_function (field_expression (field_identifier) @name))) @reference.call
(call_expression (generic_function (scoped_identifier (identifier) @name))) @reference.call
((struct_expression name: (type_identifier) @name) @reference.call
  (#not-eq? @name "Self"))
(struct_expression name: (scoped_type_identifier name: (type_identifier) @name)) @reference.call
(macro_invocation macro: (identifier) @name) @reference.call.macro
(macro_invocation macro: (scoped_identifier name: (identifier) @name)) @reference.call.macro
`, true)
	definitionRefiners["rust"] = chainRefiners(mutableStatics, memberMethods("rust"))
}

// mutableStatics makes `static mut` a variable.
func mutableStatics(root *ts.Node, lang *ts.Language, _ string, _ []byte, tags []ts.Tag) map[uint32]definitionFix {
	var fixes map[uint32]definitionFix
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition") {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if name == nil {
			continue
		}
		item := name.Parent()
		if item == nil || item.Type(lang) != "static_item" {
			continue
		}
		for _, kid := range item.Children() {
			if c := kid; c != nil && c.Type(lang) == "mutable_specifier" {
				if fixes == nil {
					fixes = map[uint32]definitionFix{}
				}
				fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.variable"}
			}
		}
	}
	return fixes
}

// appendRustNestedMacroTags extracts `macro_rules! name` definitions nested
// inside an outer `macro_definition`'s `token_tree` (for example anyhow's
// `__ensure` wrapper that emits `macro_rules! ensure`).
func appendRustNestedMacroTags(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	if root == nil {
		return tags
	}
	seen := make(map[uint32]bool, 8)
	for _, t := range tags {
		if strings.HasPrefix(t.Kind, "definition") {
			seen[t.NameRange.StartByte] = true
		}
	}
	stack := []*ts.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if n.Type(lang) == "token_tree" {
			cc := n.ChildCount()
			for i := 0; i+2 < cc; i++ {
				kw := n.Child(i)
				bang := n.Child(i + 1)
				name := n.Child(i + 2)
				if kw == nil || bang == nil || name == nil {
					continue
				}
				if kw.Type(lang) == "identifier" && kw.Text(src) == "macro_rules" &&
					bang.Type(lang) == "!" && name.Type(lang) == "identifier" {
					nm := name.Text(src)
					if nm != "" && !strings.HasPrefix(nm, "$") && !seen[name.StartByte()] {
						seen[name.StartByte()] = true
						tags = append(tags, ts.Tag{
							Kind:      "definition.function.macro",
							Name:      nm,
							NameRange: name.Range(),
							Range: ts.Range{
								StartByte:  kw.StartByte(),
								EndByte:    name.EndByte(),
								StartPoint: kw.StartPoint(),
								EndPoint:   name.EndPoint(),
							},
						})
					}
				}
			}
		}
		kids := n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, kids[i])
		}
	}
	return tags
}
