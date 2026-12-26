package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// C++: the C declarations plus classes, enums and out-of-line members.
//
// The query the library infers is replaced for the reasons lang_c.go gives, and
// for three more:
//
//   - `class Cache;` and `struct Foo;` are forward declarations. They name a
//     type and define nothing, and a symbol for one is where an inheritance
//     edge ends instead of at the definition. A class or struct is a
//     definition only when it has a body (the supplement in queries.go says
//     so for both).
//   - A member defined outside its class, `void Table::Open(int) { }`, has a
//     qualified_identifier for a name and matched nothing. It is recorded as a
//     method named by its last segment; shape.go reads the owner from the
//     source (`Table.Open`), and a namespace in front (`ns::Table::Open`) does
//     not change either.
//   - The same for a function returning a pointer or a reference, which has a
//     pointer_declarator or reference_declarator in between.
//   - A conversion operator, `operator bool() const`, has an operator_cast for
//     a declarator, in its class and out of line, and matched nothing: the
//     calls in its body were the enclosing namespace's. The node spans the
//     parameter list too, so the name is cut before it (cppOperatorName):
//     `operator bool`, as `operator==` is named.
//   - A pure virtual member, `virtual int find(int) = 0;`, has no body to be
//     defined by: the declaration is the only place an abstract class says it
//     has the member, and a call through a pointer to that class is a call of
//     it. Other declarations stay out, since their definition is elsewhere,
//     and so does a pure destructor, which must be defined.
func init() {
	registerNameFix("cpp", cppOperatorName)
	registerDefinitions("cpp", `
(function_definition (function_declarator (identifier) @name) body: (_) @_body (#not-match? @_body "^=")) @definition.function
(function_definition (function_declarator (field_identifier) @name) body: (_) @_body (#not-match? @_body "^=")) @definition.function
(function_definition [
  (pointer_declarator (function_declarator [(identifier) (field_identifier)] @name))
  (pointer_declarator (pointer_declarator (function_declarator [(identifier) (field_identifier)] @name)))
  (reference_declarator (function_declarator [(identifier) (field_identifier)] @name))
] body: (_) @_body (#not-match? @_body "^=")) @definition.function

(function_definition [
  (function_declarator [(destructor_name) (operator_name)] @name)
  (pointer_declarator (function_declarator (operator_name) @name))
  (pointer_declarator (pointer_declarator (function_declarator (operator_name) @name)))
  (reference_declarator (function_declarator (operator_name) @name))
] body: (_) @_body (#not-match? @_body "^=")) @definition.method

(function_definition [
  (function_declarator (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .))
  (function_declarator (qualified_identifier (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .) .))
  (function_declarator (qualified_identifier (qualified_identifier (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .) .) .))
  (pointer_declarator (function_declarator (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .)))
  (pointer_declarator (function_declarator (qualified_identifier (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .) .)))
  (pointer_declarator (function_declarator (qualified_identifier (qualified_identifier (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .) .) .)))
  (reference_declarator (function_declarator (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .)))
  (reference_declarator (function_declarator (qualified_identifier (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .) .)))
  (reference_declarator (function_declarator (qualified_identifier (qualified_identifier (qualified_identifier [(identifier) (destructor_name) (operator_name)] @name .) .) .)))
] body: (_) @_body (#not-match? @_body "^=")) @definition.method

(function_definition [
  (operator_cast) @name
  (qualified_identifier (operator_cast) @name .)
  (qualified_identifier (qualified_identifier (operator_cast) @name .) .)
] body: (_) @_body (#not-match? @_body "^=")) @definition.method

(field_declaration [
  (function_declarator [(field_identifier) (operator_name)] @name)
  (pointer_declarator (function_declarator [(field_identifier) (operator_name)] @name))
  (pointer_declarator (pointer_declarator (function_declarator [(field_identifier) (operator_name)] @name)))
  (reference_declarator (function_declarator [(field_identifier) (operator_name)] @name))
] default_value: (number_literal) @_zero (#eq? @_zero "0")) @definition.method

(type_definition (type_identifier) @name .) @definition.type
(type_definition (function_declarator (parenthesized_declarator (pointer_declarator (type_identifier) @name)))) @definition.type
(type_definition (pointer_declarator (function_declarator (parenthesized_declarator (pointer_declarator (type_identifier) @name))))) @definition.type

(function_definition (function_declarator (function_declarator (identifier) @name)) body: (_) @_body (#not-match? @_body "^=")) @definition.function

(call_expression (identifier) @name) @reference.call
(call_expression (field_expression (field_identifier) @name)) @reference.call
(call_expression (template_function name: (identifier) @name)) @reference.call
(call_expression (field_expression (template_method name: (field_identifier) @name))) @reference.call
(call_expression (qualified_identifier [(identifier) (template_function name: (identifier) @name)] @name .)) @reference.call
(call_expression (qualified_identifier (qualified_identifier [(identifier) (template_function name: (identifier) @name)] @name .) .)) @reference.call
(call_expression (qualified_identifier (qualified_identifier (qualified_identifier [(identifier) (template_function name: (identifier) @name)] @name .) .) .)) @reference.call
(new_expression type: (type_identifier) @name @reference.call.new)
(new_expression type: (template_type name: (type_identifier) @name) @reference.call.new)
(new_expression type: (qualified_identifier name: (type_identifier) @name) @reference.call.new)
(new_expression type: (qualified_identifier name: (template_type name: (type_identifier) @name)) @reference.call.new)

(declaration type: (type_identifier) @name @reference.call.new (init_declarator declarator: (identifier) value: (argument_list)))
(declaration type: (type_identifier) @name @reference.call.new (init_declarator declarator: (identifier) value: (initializer_list)))
(declaration type: (template_type name: (type_identifier) @name) @reference.call.new (init_declarator declarator: (identifier) value: (argument_list)))
(declaration type: (template_type name: (type_identifier) @name) @reference.call.new (init_declarator declarator: (identifier) value: (initializer_list)))
(declaration type: (qualified_identifier scope: (namespace_identifier) @_s name: (type_identifier) @name) @reference.call.new (init_declarator declarator: (identifier) value: (argument_list)) (#not-eq? @_s "std"))
(declaration type: (qualified_identifier scope: (namespace_identifier) @_s name: (type_identifier) @name) @reference.call.new (init_declarator declarator: (identifier) value: (initializer_list)) (#not-eq? @_s "std"))
(compound_statement (declaration type: (type_identifier) @name @reference.call.new (function_declarator declarator: (identifier) parameters: (parameter_list . (parameter_declaration type: (type_identifier) !declarator) .))))
(compound_statement (declaration type: (type_identifier) @name @reference.call.new (function_declarator declarator: (identifier) parameters: (parameter_list . (parameter_declaration type: (type_identifier) !declarator) (parameter_declaration type: (type_identifier) !declarator) .))))
(compound_statement (declaration type: (type_identifier) @name @reference.call.new (function_declarator declarator: (identifier) parameters: (parameter_list . (parameter_declaration type: (type_identifier) !declarator) (parameter_declaration type: (type_identifier) !declarator) (parameter_declaration type: (type_identifier) !declarator) .))))
(compound_statement (declaration type: (type_identifier) @name @reference.call.new (function_declarator declarator: (identifier) parameters: (parameter_list . (parameter_declaration type: (type_identifier) !declarator) (parameter_declaration type: (type_identifier) !declarator) (parameter_declaration type: (type_identifier) !declarator) (parameter_declaration type: (type_identifier) !declarator) .))))
(declaration type: (qualified_identifier scope: (namespace_identifier) @_s name: (template_type name: (type_identifier) @name)) @reference.call.new (init_declarator declarator: (identifier) value: (argument_list)) (#not-eq? @_s "std"))
`, true)
}

// cppOperatorName names a conversion operator by what it converts to, the text
// of its operator_cast before the parameter list, with its spaces collapsed:
// `operator const char*() const` is `operator const char*`. Any other name,
// `operator()` included, is returned as it is.
func cppOperatorName(name string) string {
	rest, ok := strings.CutPrefix(name, "operator")
	if !ok || rest == "" || isIdentByte(rest[0]) {
		return name
	}
	rest = strings.TrimSpace(rest)
	i := strings.IndexByte(rest, '(')
	if i <= 0 {
		return name
	}
	return "operator " + strings.Join(strings.Fields(rest[:i]), " ")
}

// templateParamsOf is the type parameters of the C++ template that a class or
// function is the body of: `Impl` for `template <class Impl> class P { .. }`.
func (w *shWalker) templateParamsOf(n *ts.Node) map[string]string {
	parent := n.Parent()
	if parent == nil || parent.Type(w.lang) != "template_declaration" {
		return nil
	}
	var out map[string]string
	params := parent.ChildByFieldName("parameters", w.lang)
	if params == nil {
		return nil
	}
	for i := 0; i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		if p == nil {
			continue
		}
		switch p.Type(w.lang) {
		case "type_parameter_declaration", "optional_type_parameter_declaration", "variadic_type_parameter_declaration":
			if name := p.NamedChild(0); name != nil && name.Type(w.lang) == "type_identifier" {
				if out == nil {
					out = map[string]string{}
				}
				out[w.text(name)] = ""
			}
		}
	}
	return out
}

// templateParam reports whether a C++ type name is a parameter of a template
// the scope is in: any class can stand there, and a class that happens to have
// the parameter's name is not what a value of that type is.
func (w *shWalker) templateParam(scope int, name string) bool {
	if name == "" || (w.language != "cpp" && w.language != "cuda") {
		return false
	}
	for i := scope; i >= 0 && i < len(w.scopes); i = w.scopes[i].parent {
		if _, ok := w.scopes[i].generics[name]; ok {
			return true
		}
	}
	return false
}
