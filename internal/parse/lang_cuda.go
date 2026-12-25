package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// CUDA is C++ with kernels. `void Ctx::run() { }` is the method `Ctx.run`, as it
// is in C++, and `maxv<int>(1, 2)`, `ns::q()` and `obj.get<T>()` are calls.
func init() {
	definitionRefiners["cuda"] = scopedMethodOwners
}

const cudaMembersAndCalls = `
(function_definition (function_declarator (qualified_identifier) @name)) @definition.method
(function_definition (pointer_declarator (function_declarator (qualified_identifier) @name))) @definition.method
(function_definition (reference_declarator (function_declarator (qualified_identifier) @name))) @definition.method

(call_expression (template_function name: (identifier) @name)) @reference.call
(call_expression (field_expression (template_method name: (field_identifier) @name))) @reference.call
(call_expression (qualified_identifier [(identifier) (template_function name: (identifier) @name)] @name .)) @reference.call
(call_expression (qualified_identifier (qualified_identifier [(identifier) (template_function name: (identifier) @name)] @name .) .)) @reference.call
`

// scopedMethodOwners makes a function defined under a qualified name,
// `a::Ctx::run`, the method run of the scope written last, `Ctx.run`. It is how
// C++ qualifies one too, so a definition in a class and one outside it are one
// name.
func scopedMethodOwners(root *ts.Node, lang *ts.Language, _ string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	var fixes map[uint32]definitionFix
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition.") {
			continue
		}
		n := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if n != nil && n.Type(lang) != "qualified_identifier" {
			n = n.Parent()
		}
		if n == nil || n.Type(lang) != "qualified_identifier" {
			continue
		}
		owner, name := cudaScopedName(n, lang, src)
		if owner == "" || name == "" {
			continue
		}
		if fixes == nil {
			fixes = map[uint32]definitionFix{}
		}
		fixes[tag.NameRange.StartByte] = definitionFix{name: name, owner: owner, kind: "definition.method"}
	}
	return fixes
}

// cudaScopedName splits a qualified name into its last scope, without template
// arguments, and what is named in it.
func cudaScopedName(n *ts.Node, lang *ts.Language, src []byte) (scope, name string) {
	for n != nil && n.Type(lang) == "qualified_identifier" {
		first, last := n.Child(0), n.Child(n.ChildCount()-1)
		if first == nil || last == nil || first == last {
			return "", ""
		}
		if first.Type(lang) == "template_type" && first.ChildCount() > 0 {
			first = first.Child(0)
		}
		if first.IsNamed() {
			scope = strings.TrimSpace(first.Text(src))
		}
		n = last
	}
	if n == nil {
		return "", ""
	}
	return scope, strings.TrimSpace(n.Text(src))
}
