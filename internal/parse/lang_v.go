package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// V. What the index holds, see fixtures/langs/v/expected.tsv.
//
//   - struct, union and enum are classes, an interface an interface, `type` a
//     type_alias, a `const` and an enum's member constants, a `__global` a variable;
//   - `fn f()` is a function. With a receiver (`fn (p Point) area()`), written on a
//     type (`fn Point.new()`) or declared in an interface it is a method, qualified by
//     that type, and an operator (`fn (a Point) + (b Point)`) is named by its symbol.
//
// Not definitions: struct fields, locals, parameters.
func init() {
	registerDefinitions("v", `
(struct_declaration ["struct" "union"] . (identifier) @name) @definition.class
(enum_declaration "enum" . (identifier) @name) @definition.class
(enum_field_definition . (identifier) @name) @definition.constant
(interface_declaration "interface" . (identifier) @name) @definition.interface
(interface_method_definition . (identifier) @name) @definition.method
(type_declaration "type" . (identifier) @name) @definition.type_alias
(const_definition . (identifier) @name) @definition.constant
(global_var_definition . (identifier) @name) @definition.variable

(function_declaration (identifier) @name) @definition.function
(function_declaration (overridable_operator) @name) @definition.method
(static_method_declaration (identifier) @name) @definition.method
`, true)
	definitionRefiners["v"] = vOwners
}

// vOwners qualifies a member by its type: the one around it, or the one its
// receiver names, which also makes a function a method.
func vOwners(root *ts.Node, lang *ts.Language, filePath string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	fixes := ownersBy(map[string]string{"enum_declaration": "identifier", "interface_declaration": "identifier"})(root, lang, filePath, src, tags)
	if fixes == nil {
		fixes = map[uint32]definitionFix{}
	}
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if tag.Kind != "definition.function" && tag.Kind != "definition.method" {
			continue
		}
		decl := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		for decl != nil && decl.Type(lang) != "function_declaration" && decl.Type(lang) != "static_method_declaration" {
			decl = decl.Parent()
		}
		if decl == nil {
			continue
		}
		for _, c := range decl.Children() {
			if t := c.Type(lang); t != "receiver" && t != "static_receiver" {
				continue
			}
			if owner := vReceiverType(c, lang, src); owner != "" {
				fixes[tag.NameRange.StartByte] = definitionFix{owner: owner, kind: "definition.method"}
			}
		}
	}
	return fixes
}

// vReceiverType is the type a receiver names, without `mut`, `&` and type arguments.
func vReceiverType(receiver *ts.Node, lang *ts.Language, src []byte) string {
	stack := []*ts.Node{receiver}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if t := n.Type(lang); t == "type_reference_expression" || t == "reference_expression" {
			name, _, _ := strings.Cut(n.Text(src), "[")
			return strings.TrimSpace(name)
		}
		kids := n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, kids[i])
		}
	}
	return ""
}
