package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Arduino. The grammar is C++ with sketch conventions (setup, loop, .ino).
// What the index holds, see fixtures/langs/arduino/expected.tsv.
//
// The inferred query takes function definitions, typedefs and named
// classes and structs, and nothing else: no global (pin numbers, state
// variables and objects such as `Servo myServo;` are most of a sketch's named
// declarations), no #define, no enum, no union, no `using`, no method
// declaration in a class. It also records a struct as a "type". It is replaced.
//
//   - a function definition or prototype is a function; the same inside a
//     class body, or with a qualified name (`int Sensor::read()`), is a
//     method. Constructors, destructors (named with the ~) and operators are
//     methods;
//   - class, struct, union and enum (also `enum class`) with a body are
//     classes; `typedef struct { } Name;` is a class named Name; any other
//     typedef and `using Name = ...` is a type_alias; a namespace is a
//     namespace;
//   - #define NAME is a constant and #define NAME(args) is a function;
//   - a global (file or namespace scope) declaration is a constant when its
//     type says const or constexpr and a variable otherwise; arrays and
//     pointers count, `int a = 1, b = 2;` gives both, a prototype does not. An
//     object built with names (`DHT dht(DHTPIN, DHTTYPE);`) has the shape of a
//     prototype, and is a variable unless something says it is one (arduinoObject);
//   - a field of a class, struct or union is a field;
//   - locals, parameters, enumerators and forward declarations of types
//     (`class Foo;`) are not definitions.
//
// The runtime analyses each pattern against the grammar the first time a query
// runs, about 20 ms apiece here, and one pattern for each scope a declaration can
// be in was 250 of them. The query says only what a declaration is, and
// refineArduino reads its scope from the tree.
//
// A member function is qualified by its class, wherever it is defined
// (`Motor.on` for `void Motor::on() { }`).
func init() {
	registerDefinitions("arduino", arduinoFunctions()+arduinoDefinitions, true)
	definitionRefiners["arduino"] = chainRefiners(refineArduino, scopedMethodOwners)
}

// arduinoFunctions are a function defined or declared anywhere, its declarator
// possibly under pointer or reference declarators (`char *name()`, `Foo &get()`).
func arduinoFunctions() string {
	fn := "(function_declarator . [(identifier) (field_identifier) (destructor_name) (operator_name) (qualified_identifier)] @name)"
	var b strings.Builder
	for _, node := range []string{"function_definition", "declaration", "field_declaration"} {
		for _, shape := range []string{fn, "(pointer_declarator " + fn + ")", "(reference_declarator " + fn + ")", "(pointer_declarator (pointer_declarator " + fn + "))"} {
			b.WriteString("(" + node + " " + shape + ") @definition.function\n")
		}
	}
	return b.String()
}

const arduinoDefinitions = `

(class_specifier . (type_identifier) @name (field_declaration_list)) @definition.class
(struct_specifier . (type_identifier) @name (field_declaration_list)) @definition.class
(union_specifier . (type_identifier) @name (field_declaration_list)) @definition.class
(enum_specifier . (type_identifier) @name (enumerator_list)) @definition.class
(namespace_definition . (namespace_identifier) @name) @definition.namespace

(type_definition
  [(struct_specifier (field_declaration_list)) (union_specifier (field_declaration_list))
   (enum_specifier (enumerator_list)) (class_specifier (field_declaration_list))]
  . (type_identifier) @name .) @definition.class
(type_definition
  . [(primitive_type) (sized_type_specifier) (type_identifier) (qualified_identifier) (template_type)]
  . (type_identifier) @name .) @definition.type_alias
(type_definition
  (function_declarator (parenthesized_declarator (pointer_declarator (type_identifier) @name)))) @definition.type_alias
(alias_declaration . (type_identifier) @name) @definition.type_alias

(preproc_def . (identifier) @name) @definition.constant
(preproc_function_def . (identifier) @name) @definition.function

(field_declaration (field_identifier) @name) @definition.field
(field_declaration (pointer_declarator (field_identifier) @name)) @definition.field
(field_declaration (array_declarator . (field_identifier) @name)) @definition.field

(declaration (identifier) @name) @definition.variable
(declaration (array_declarator . (identifier) @name)) @definition.variable
(declaration (array_declarator (array_declarator . (identifier) @name))) @definition.variable
(declaration (pointer_declarator (identifier) @name)) @definition.variable
(declaration (init_declarator . (identifier) @name)) @definition.variable
(declaration (init_declarator . (array_declarator . (identifier) @name))) @definition.variable
(declaration (init_declarator . (array_declarator (array_declarator . (identifier) @name)))) @definition.variable
(declaration (init_declarator . (pointer_declarator (identifier) @name))) @definition.variable
`

// refineArduino reads from the tree what a declaration is: a function in the body
// of a class is a method, one with a const or constexpr type is a constant, and
// one below file and namespace scope is a local and no definition.
func refineArduino(root *ts.Node, lang *ts.Language, _ string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	fixes := map[uint32]definitionFix{}
	byRange := newDescIndex(root)
	// The names a parameter list can hold without a parameter name: the types and
	// the functions this file defines.
	types, defined := map[string]bool{"String": true}, map[string]bool{}
	declaring := make([]*ts.Node, len(tags))
	for i, tag := range tags {
		switch tag.Kind {
		case "definition.class", "definition.type_alias":
			types[tag.Name] = true
		case "definition.function", "definition.variable", "definition.field":
			n := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
			for n != nil && !arduinoDeclaring[n.Type(lang)] {
				n = n.Parent()
			}
			if declaring[i] = n; n != nil && n.Type(lang) == "function_definition" {
				defined[tag.Name] = true
			}
		}
	}
	// `int a, b, c;` is one declaration of many names: it is read once.
	constants, objects := map[uint32]bool{}, map[uint32]bool{}
	once := func(read map[uint32]bool, n *ts.Node, is func() bool) bool {
		answer, known := read[n.StartByte()]
		if !known {
			answer = is()
			read[n.StartByte()] = answer
		}
		return answer
	}
	for i, tag := range tags {
		n := declaring[i]
		if n == nil {
			continue
		}
		at, typ, scope := tag.NameRange.StartByte, n.Type(lang), arduinoScope(n, lang)
		switch {
		case typ == "preproc_function_def":
		case tag.Kind == "definition.field":
			if scope != "class" {
				fixes[at] = definitionFix{drop: true}
			}
		case tag.Kind == "definition.function" && scope == "class":
			fixes[at] = definitionFix{kind: "definition.method"}
		case typ == "function_definition":
		case scope != "file":
			fixes[at] = definitionFix{drop: true}
		case tag.Kind == "definition.variable":
			if once(constants, n, func() bool { return arduinoConstant(n, lang, src) }) {
				fixes[at] = definitionFix{kind: "definition.constant"}
			}
		case !defined[tag.Name] && once(objects, n, func() bool { return arduinoObject(n, lang, src, types) }):
			fixes[at] = definitionFix{kind: "definition.variable"}
		}
	}
	return fixes
}

var arduinoDeclaring = map[string]bool{
	"function_definition": true, "declaration": true, "field_declaration": true, "preproc_function_def": true,
}

// arduinoScope is where a declaration stands: "class" in the body of a class,
// struct or union, "file" at file or namespace scope, and "" anywhere else. An
// #if around it, at any depth, changes nothing.
func arduinoScope(n *ts.Node, lang *ts.Language) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Type(lang) {
		case "field_declaration_list":
			return "class"
		case "translation_unit":
			return "file"
		case "namespace_definition", "declaration_list", "linkage_specification",
			"preproc_if", "preproc_ifdef", "preproc_else", "preproc_elif", "preproc_elifdef":
		default:
			return ""
		}
	}
	return ""
}

func arduinoConstant(decl *ts.Node, lang *ts.Language, src []byte) bool {
	for _, c := range decl.Children() {
		if c != nil && c.Type(lang) == "type_qualifier" {
			if q := c.Text(src); q == "const" || q == "constexpr" {
				return true
			}
		}
	}
	return false
}

// arduinoObject reports whether a declaration that reads as a prototype builds
// an object: its type is a class by name, and its parameters are all bare names
// (`DHT dht(DHTPIN, DHTTYPE);`), none a type this file declares, String or a
// name that ends in _t. `void f(Foo);` and `Foo f(int);` declare a function.
func arduinoObject(decl *ts.Node, lang *ts.Language, src []byte, types map[string]bool) bool {
	var fn *ts.Node
	named := false
	for _, c := range decl.Children() {
		switch {
		case c == nil:
		case c.Type(lang) == "type_identifier":
			named = true
		case c.Type(lang) == "function_declarator":
			fn = c
		}
	}
	if !named || fn == nil || fn.ChildCount() != 2 || fn.Child(1).Type(lang) != "parameter_list" {
		return false
	}
	params := fn.Child(1)
	if params.NamedChildCount() == 0 {
		return false
	}
	for _, p := range params.Children() {
		if p == nil || !p.IsNamed() {
			continue
		}
		if p.Type(lang) != "parameter_declaration" || p.ChildCount() != 1 || p.Child(0).Type(lang) != "type_identifier" {
			return false
		}
		if name := p.Child(0).Text(src); types[name] || strings.HasSuffix(name, "_t") {
			return false
		}
	}
	return true
}
