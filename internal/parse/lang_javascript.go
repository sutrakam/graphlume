package parse

import (
	"path"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/sutrakam/graphlume/pkg/model"
)

// JavaScript, TypeScript and TSX: the definitions and references the shared
// inferred query does not know. What the index holds, see
// fixtures/langs/javascript, fixtures/langs/typescript and fixtures/langs/tsx.
//
// The three grammars share every node type used below, so one body of patterns
// and one refiner serve all three; lang_typescript.go and lang_tsx.go register
// them, and the JSX patterns belong to the two grammars that have JSX.
//
// # Why a refiner and not only a query
//
// A query says which shape of statement to look at. It cannot say whether
// `app.init = function init() {}` defines `init` OF `app` (because `app` is an
// object this file declares at its top level) or only assigns to a property of
// something unknown (because it is not), and it cannot name a definition after
// the file it is in. The refiner reads the same tree for exactly those facts:
// it drops a tag that is not a definition, names the ones the file names, and
// says which object a method belongs to. Every rule is listed here, once.
//
// # CommonJS, and the limits
//
//	exports.parse = function () {}            function  parse
//	module.exports.parse = (x) => x           function  parse
//	exports.Router = class Router {}          class     Router
//	module.exports = function createApp() {}  function  createApp
//	module.exports = function () {}           function  named after the file
//	module.exports = class {}                 class     named after the file
//	module.exports = { a() {}, b: () => 1 }   method a (the inferred query),
//	                                          function b
//	Foo.prototype.bar = function () {}        method    bar, owned by Foo
//	obj.name = function () {}                 method    name, owned by obj
//
// The first five and the object literal are definitions only when the
// statement is at the top level of the file: directly, or as the value of a
// top-level `var x = ` / chain of assignments (`var app = exports =
// module.exports = {}`). `exports.x = ...` inside a function is an assignment
// to a property of whatever `exports` is there.
//
// `obj.name = function` is a definition only when it is a top-level statement
// AND obj is declared at the top level of the same file (`var obj = {}`,
// `function obj() {}`, `class obj {}`, `const obj = require(...)` is NOT: the
// object belongs to another file). Everything else — `this.x = function`,
// `a.b.c = function`, `obj.x = function` inside a function body, `obj.x =
// someName` — is an assignment and not a definition.
//
// `Foo.prototype.bar = function` is a definition wherever it is written:
// nothing else is spelled that way. Its owner is Foo whether or not Foo is
// declared in the file, and when the file declares `function Foo` the
// declaration is a class (an ES5 constructor is the class of its prototype).
//
// A chain `res.set = res.header = function header() {}` defines both names.
// The name is the PROPERTY, not the function expression's own name: the
// expression's name is local to its body, and `res.type(...)` is how it is
// called.
//
// # The file's name
//
// An anonymous `module.exports = function () {}` is what a caller reaches
// through `require('./x')`, and the caller names it, so the one stable name the
// definition has is the file's: the base name without its extension, with
// `index` replaced by the directory's name, and hyphens or dots turned to
// camel case (`merge-options.js` is `mergeOptions`). A name that is still not
// an identifier gives no symbol.
//
// # Constants and wrapped components
//
// At the top level of a file (and `export` only there):
//
//	const X = () => {}, = function () {}      function  (as before)
//	const X = forwardRef(...), memo(...),     function  a component built by
//	  lazy(...), observer(...),                          a wrapper is called to
//	  defineComponent(...), styled.x`...`,               render, so it is one
//	  styled(Y)`...`, React.memo(...)
//	const X = class {}                        class
//	const Ctx = createContext(...)            constant
//	export const MAX = 5                      constant  (export let/var: variable)
//	const cva = build(); export { cva }       constant  (named in an export clause)
//
// A non-exported `const x = 5` is not a definition. The inferred function
// patterns are untouched, and still find a local `const f = () => {}`.

// scriptDefinitions are the patterns every script grammar shares.
const scriptDefinitions = `
(assignment_expression
  left: (member_expression property: (property_identifier) @name)
  right: [(function_expression) (arrow_function) (class) (assignment_expression)]) @definition.method

(assignment_expression
  left: (member_expression)
  right: (object (pair key: (property_identifier) @name value: [(function_expression) (arrow_function)]) @definition.function))

(variable_declarator
  value: (object (pair key: (property_identifier) @name value: [(function_expression) (arrow_function)]) @definition.function))

(pair
  key: (property_identifier)
  value: (object (pair key: (property_identifier) @name value: [(function_expression) (arrow_function)]) @definition.method))

(pair
  key: (property_identifier) @name
  value: (call_expression function: (member_expression object: (identifier) property: (property_identifier)))) @definition.function

(program
  (export_statement
    (lexical_declaration
      (variable_declarator name: (identifier) @name)) @definition.constant))
(program
  (export_statement
    (variable_declaration
      (variable_declarator name: (identifier) @name)) @definition.variable))
(program
  (lexical_declaration
    (variable_declarator name: (identifier) @name)) @definition.constant)
(program
  (variable_declaration
    (variable_declarator name: (identifier) @name)) @definition.variable)
` + scriptDestructured

// scriptDestructured are the names a top-level destructuring declares, every
// one a candidate the refiner keeps only as a destructured alias (see
// refineDestructured).
const scriptDestructured = `
(program
  [(lexical_declaration
     (variable_declarator name: (object_pattern [
       (shorthand_property_identifier_pattern) @name
       (pair_pattern value: (identifier) @name)])))
   (variable_declaration
     (variable_declarator name: (object_pattern [
       (shorthand_property_identifier_pattern) @name
       (pair_pattern value: (identifier) @name)])))] @definition.constant)
(program
  (export_statement
    [(lexical_declaration
       (variable_declarator name: (object_pattern [
         (shorthand_property_identifier_pattern) @name
         (pair_pattern value: (identifier) @name)])))
     (variable_declaration
       (variable_declarator name: (object_pattern [
         (shorthand_property_identifier_pattern) @name
         (pair_pattern value: (identifier) @name)])))] @definition.constant))
`

// scriptNewReferences make `new Foo(...)` a call on Foo. The tagged node is
// the callee, so the shape of the call is read from it and not from the `new`
// keyword in front.
// tsNonNullCalls are the calls `this.f!(x)` and `f!(x)`; JavaScript has no
// non-null assertion.
const tsNonNullCalls = `(call_expression function: (non_null_expression (member_expression property: (property_identifier) @name))) @reference.call
(call_expression function: (non_null_expression (identifier) @name)) @reference.call
`

// tsTypeReferences make a type written in a type position a use of that type
// (reference.type, bound only to a class, interface or type alias): an
// Angular constructor parameter `private articles: ArticlesService`, a field
// or variable's declared type, a return type. `inject(ArticlesService)`, the
// function form of the same injection, names the type as its token.
const tsTypeReferences = `
(type_annotation (type_identifier) @name @reference.type)
(type_annotation (generic_type name: (type_identifier) @name) @reference.type)
(call_expression
  function: (identifier) @_inject
  arguments: (arguments . (identifier) @name @reference.type)
  (#eq? @_inject "inject"))
`

const scriptNewReferences = `

(new_expression constructor: (identifier) @name @reference.call)
(new_expression constructor: (member_expression property: (property_identifier) @name) @reference.call)
`

// jsxReferences make using a component a reference to it. See the decision in
// lang_tsx.go.
const jsxReferences = `
(jsx_opening_element
  name: (identifier) @name @reference.call
  (#match? @name "^[A-Z]"))
(jsx_self_closing_element
  name: (identifier) @name @reference.call
  (#match? @name "^[A-Z]"))
(jsx_opening_element
  name: (member_expression property: (property_identifier) @name) @reference.call
  (#not-any-of? @name "Provider" "Consumer"))
(jsx_self_closing_element
  name: (member_expression property: (property_identifier) @name) @reference.call
  (#not-any-of? @name "Provider" "Consumer"))
(jsx_opening_element
  name: (member_expression
    object: (identifier) @name @reference.jsx
    property: (property_identifier) @_context)
  (#any-of? @_context "Provider" "Consumer"))
`

// definitionFix is what a refiner says about one definition tag, keyed by the
// start byte of the tag's name.
type definitionFix struct {
	// drop removes the tag: the pattern matched a shape that is not a
	// definition.
	drop bool
	// name replaces the captured name; "" keeps it.
	name string
	// kind replaces the tag kind ("definition.class"); "" keeps it.
	kind string
	// owner is the type or object the definition is a member of; the symbol's
	// qualified name becomes owner.name.
	owner string
	// endLine and endCol, when endLine is set, replace the end of the symbol's
	// range. For a declaration the grammar writes as a signature and a sibling
	// body (Dart), where the query can capture only the signature.
	endLine, endCol int
	// flags are model.SymbolFlag* bits to set on the symbol.
	flags int
}

// definitionRefiner reads facts about a file's definitions that no query can
// state. It returns nothing for a tag it has no opinion on.
type definitionRefiner func(root *ts.Node, lang *ts.Language, path string, src []byte, tags []ts.Tag) map[uint32]definitionFix

var definitionRefiners = map[string]definitionRefiner{}

// refineDefinitions asks the language's refiner, if it has one, behind a panic
// barrier: the tree was built from a file this project did not write.
func (p *genericParser) refineDefinitions(tree *ts.Tree, src []byte, path string, tags []ts.Tag) (fixes map[uint32]definitionFix) {
	fn := definitionRefiners[p.entry.Name]
	if fn == nil || tree == nil || len(tags) == 0 {
		return nil
	}
	defer func() {
		if recover() != nil {
			RecoveredPanics.Add(1)
			fixes = nil
		}
	}()
	root := tree.RootNode()
	if root == nil {
		return nil
	}
	return fn(root, p.lang, path, src, tags)
}

// registerScriptLanguage registers the shared patterns and the refiner for one
// of the three grammars, with extra patterns only that grammar can parse.
func registerScriptLanguage(language, extra string) {
	private := privateMembers
	if language == "javascript" {
		private += jsPrivateFields
	} else {
		private += tsPrivateFields + tsNamespaces
		// An overload signature is folded into the implementation that follows
		// it, see tsStubName.
		registerStubFold(language, tsStubName)
	}
	registerDefinitions(language, scriptDefinitions+private+scriptNewReferences+extra, false)
	definitionRefiners[language] = refineScriptDefinitions
}

// # Private members, namespaces and overload signatures
//
// A `#name` member is a private_property_identifier, a node type of its own
// that the inferred patterns (which name property_identifier) never see: hono
// declares its internal state and helpers that way, and 19 of the 20
// definitions missed there and 6 of the 13 call sites missed were `#name`. A
// member is named WITH its `#`, as the language writes it: `#init` and `init`
// are two different members of one class, and `this.#init()` can only be the
// first.
//
//	#status = 200            field    #status        (public_field_definition in
//	static #count = 0        field    #count          TypeScript, field_definition
//	                                                  in JavaScript)
//	#init(a) {}              method   #init
//	get #size() {}           method   #size
//	this.#init(x)            call     #init, on this
//	obj.#init(x)             call     #init, on obj
//
// JavaScript's other class fields are not definitions (see its fixture), so
// only its private ones are added: a `#field` is a member nothing outside the
// class can name, which is the case for finding it by name here.
//
// `namespace Outer { ... }` and `namespace A.B { ... }` are packages, named as
// written. Members inside are not qualified by it: they stay what they were
// (`inner` is a function), because the call `Outer.inner()` reaches them by the
// plain name too. `declare module "x" {}` and `declare global {}` are not
// namespaces of the program and are left out.
const (
	privateMembers = `
(method_definition name: (private_property_identifier) @name) @definition.method
(call_expression function: (member_expression property: (private_property_identifier) @name)) @reference.call
`
	tsPrivateFields = `
(public_field_definition name: (private_property_identifier) @name) @definition.field
`
	jsPrivateFields = `
(field_definition property: (private_property_identifier) @name) @definition.field
`
	tsNamespaces = `
(internal_module name: (identifier) @name) @definition.module
(internal_module name: (nested_identifier) @name) @definition.module
`
)

// tsStubName reports whether the name belongs to a declaration with no body: a
// function overload signature, or a method signature of a class or interface.
// `function f(a: string): void; function f(a: number): void; function f(a:
// any) {}` is one function, not three, and so is a method overloaded the same
// way. A signature is folded into the declaration that follows it.
func tsStubName(name *ts.Node, lang *ts.Language, _ []byte) bool {
	parent := name.Parent()
	if parent == nil {
		return false
	}
	switch parent.Type(lang) {
	case "function_signature", "method_signature", "abstract_method_signature":
		return true
	}
	return false
}

// scriptNode is a node and the path from the root to it.
type scriptNode struct {
	n    *ts.Node
	path []*ts.Node
}

// scriptRefiner is one refinement of one file.
type scriptRefiner struct {
	lang *ts.Language
	src  []byte
	file string
	root *ts.Node

	// top holds the names the file declares at its top level, and listed the
	// names an `export { a, b as c }` clause exports.
	top    map[string]bool
	listed map[string]bool
	// imported holds every name an import statement's clause writes.
	imported map[string]bool
	// handed holds the top-level names the module gives to other files
	// without an export clause: `export default name`, `module.exports =
	// name`, `module.exports = { name }` and `exports.x = name`.
	handed map[string]bool
	// called holds the names the file invokes as a bare `name(...)`, read on
	// first use.
	called map[string]bool
}

func (r *scriptRefiner) typ(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Type(r.lang)
}

func (r *scriptRefiner) text(n *ts.Node) string {
	if n == nil {
		return ""
	}
	return n.Text(r.src)
}

func (r *scriptRefiner) field(n *ts.Node, name string) *ts.Node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(name, r.lang)
}

// find returns the node whose range is exactly [start, end), outermost first,
// with its ancestors. Children are in source order, so each level is a binary
// search and not a scan: a file of thousands of statements asks this for
// thousands of tags.
func (r *scriptRefiner) find(start, end uint32) (scriptNode, bool) {
	n := r.root
	path := []*ts.Node{n}
	for n != nil {
		if n.StartByte() == start && n.EndByte() == end {
			// A statement written without its semicolon has the range of its
			// expression: the node wanted is the innermost of the two.
			for {
				var same *ts.Node
				for _, kid := range n.Children() {
					if c := kid; c != nil && c.IsNamed() && c.StartByte() == start && c.EndByte() == end {
						same = c
						break
					}
				}
				if same == nil {
					break
				}
				n = same
				path = append(path, n)
			}
			return scriptNode{n: n, path: path}, true
		}
		count := n.ChildCount()
		lo, hi := 0, count
		for lo < hi {
			mid := (lo + hi) / 2
			c := n.Child(mid)
			if c == nil || c.EndByte() <= start {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		var next *ts.Node
		if lo < count {
			if c := n.Child(lo); c != nil && c.StartByte() <= start && c.EndByte() >= end {
				next = c
			}
		}
		if next == nil {
			return scriptNode{}, false
		}
		n = next
		path = append(path, n)
	}
	return scriptNode{}, false
}

// collectTop records the names a file declares at its top level, and the
// names an `export { ... }` clause lists.
func (r *scriptRefiner) collectTop() {
	r.top = make(map[string]bool, 16)
	r.listed = make(map[string]bool, 8)
	r.imported = make(map[string]bool, 8)
	r.handed = make(map[string]bool, 4)
	for i := 0; i < r.root.NamedChildCount(); i++ {
		stmt := r.root.NamedChild(i)
		if r.typ(stmt) == "expression_statement" && stmt.NamedChildCount() > 0 {
			r.collectHanded(stmt.NamedChild(0))
			continue
		}
		if r.typ(stmt) == "import_statement" {
			for j := 0; j < stmt.NamedChildCount(); j++ {
				if clause := stmt.NamedChild(j); r.typ(clause) == "import_clause" {
					r.collectIdentifiers(clause, r.imported)
				}
			}
			continue
		}
		if r.typ(stmt) == "export_statement" {
			if v := r.field(stmt, "value"); r.typ(v) == "identifier" {
				r.handed[r.text(v)] = true
			}
			if r.field(stmt, "source") == nil {
				for j := 0; j < stmt.NamedChildCount(); j++ {
					clause := stmt.NamedChild(j)
					if r.typ(clause) != "export_clause" {
						continue
					}
					for k := 0; k < clause.NamedChildCount(); k++ {
						if spec := clause.NamedChild(k); r.typ(spec) == "export_specifier" {
							if name := r.field(spec, "name"); name != nil {
								r.listed[r.text(name)] = true
							}
						}
					}
				}
			}
			if d := r.field(stmt, "declaration"); d != nil {
				stmt = d
			}
		}
		switch r.typ(stmt) {
		case "lexical_declaration", "variable_declaration":
			for j := 0; j < stmt.NamedChildCount(); j++ {
				d := stmt.NamedChild(j)
				if r.typ(d) != "variable_declarator" {
					continue
				}
				if name := r.field(d, "name"); r.typ(name) == "identifier" {
					r.top[r.text(name)] = true
				}
			}
		case "function_declaration", "generator_function_declaration", "class_declaration", "abstract_class_declaration":
			if name := r.field(stmt, "name"); name != nil {
				r.top[r.text(name)] = true
			}
		}
	}
}

// collectHanded records the names a CommonJS export statement hands out:
// the right side of `module.exports = name`, `module.exports.x = name` and
// `exports.x = name`, and the plain-name entries of `module.exports = {
// name, key: name }`.
func (r *scriptRefiner) collectHanded(n *ts.Node) {
	if r.typ(n) != "assignment_expression" {
		return
	}
	left := r.field(n, "left")
	if r.typ(left) != "member_expression" {
		return
	}
	object := r.field(left, "object")
	target := r.text(left)
	whole := target == "module.exports"
	if !whole && r.text(object) != "module.exports" && r.text(object) != "exports" {
		return
	}
	value := r.finalValue(r.field(n, "right"))
	switch r.typ(value) {
	case "identifier":
		r.handed[r.text(value)] = true
	case "object":
		if !whole {
			return
		}
		for i := 0; i < value.NamedChildCount(); i++ {
			e := value.NamedChild(i)
			switch r.typ(e) {
			case "shorthand_property_identifier":
				r.handed[r.text(e)] = true
			case "pair":
				if v := r.field(e, "value"); r.typ(v) == "identifier" {
					r.handed[r.text(v)] = true
				}
			}
		}
	}
}

// instanceValue reports whether a value is an object made at load time: a
// construction, a call that is no require, or one of those behind `||`, `??`,
// `await`, a cast or parentheses (`global.prisma || new PrismaClient()`). A
// literal, an object literal or another name is not one.
func (r *scriptRefiner) instanceValue(v *ts.Node, depth int) bool {
	if v == nil || depth > 6 {
		return false
	}
	switch r.typ(v) {
	case "new_expression":
		return true
	case "call_expression":
		return !r.requireValue(v)
	case "binary_expression":
		return r.instanceValue(r.field(v, "left"), depth+1) || r.instanceValue(r.field(v, "right"), depth+1)
	case "await_expression", "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
		if v.NamedChildCount() == 0 {
			return false
		}
		return r.instanceValue(v.NamedChild(0), depth+1)
	case "member_expression":
		// `require('x').default` and `createApp().server`.
		return !r.requireValue(v) && r.instanceValue(r.field(v, "object"), depth+1)
	}
	return false
}

// requireValue reports whether a value is `require(...)` or `import(...)`,
// with or without a member read after it: what another module exports.
func (r *scriptRefiner) requireValue(v *ts.Node) bool {
	for i := 0; i < 8 && v != nil; i++ {
		switch r.typ(v) {
		case "member_expression":
			v = r.field(v, "object")
		case "await_expression", "parenthesized_expression":
			if v.NamedChildCount() == 0 {
				return false
			}
			v = v.NamedChild(0)
		case "call_expression":
			fn := r.field(v, "function")
			return r.typ(fn) == "import" || (r.typ(fn) == "identifier" && r.text(fn) == "require")
		default:
			return false
		}
	}
	return false
}

// collectIdentifiers adds every identifier under n to names.
func (r *scriptRefiner) collectIdentifiers(n *ts.Node, names map[string]bool) {
	if r.typ(n) == "identifier" {
		names[r.text(n)] = true
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		r.collectIdentifiers(n.NamedChild(i), names)
	}
}

// statementLevel reports whether a node sits in a statement at the top of the
// file: itself the statement's expression, or reached from it only through a
// chain of assignments, a declarator, or (for a pair) the object literal.
func (r *scriptRefiner) statementLevel(path []*ts.Node) bool {
	if len(path) < 3 || r.typ(path[0]) != "program" {
		return false
	}
	switch r.typ(path[1]) {
	case "expression_statement", "lexical_declaration", "variable_declaration":
	default:
		return false
	}
	for _, mid := range path[2 : len(path)-1] {
		switch r.typ(mid) {
		case "assignment_expression", "variable_declarator":
		default:
			return false
		}
	}
	return true
}

// finalValue follows `a = b = value` to its last value.
func (r *scriptRefiner) finalValue(n *ts.Node) *ts.Node {
	for i := 0; i < 8 && r.typ(n) == "assignment_expression"; i++ {
		n = r.field(n, "right")
	}
	return n
}

// objectName returns the single identifier an expression is, or "".
func (r *scriptRefiner) identifier(n *ts.Node) string {
	if r.typ(n) != "identifier" {
		return ""
	}
	return r.text(n)
}

// kindOfValue returns the definition kind a function-like value gives, or "".
func (r *scriptRefiner) kindOfValue(v *ts.Node) string {
	switch r.typ(v) {
	case "function_expression", "arrow_function", "generator_function":
		return "definition.function"
	case "class":
		return "definition.class"
	}
	return ""
}

// stemName is the name a file gives an anonymous module.exports.
func stemName(file string) string {
	file = strings.ReplaceAll(file, "\\", "/")
	base := path.Base(file)
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	if base == "index" {
		if dir := path.Base(path.Dir(file)); dir != "" && dir != "." && dir != "/" {
			base = dir
		}
	}
	var b strings.Builder
	upper := false
	for i := 0; i < len(base); i++ {
		c := base[i]
		switch {
		case c == '-' || c == '.' || c == ' ':
			upper = b.Len() > 0
		case upper && c >= 'a' && c <= 'z':
			b.WriteByte(c - 'a' + 'A')
			upper = false
		default:
			b.WriteByte(c)
			upper = false
		}
	}
	if name := b.String(); isIdentifier(name) && !strings.ContainsAny(name, "$@?!") {
		return name
	}
	return ""
}

// wrapperCallees are the functions that return a component, so that a
// constant initialised by calling one is a function that renders.
var wrapperCallees = map[string]bool{
	"forwardRef": true, "memo": true, "lazy": true, "observer": true, "defineComponent": true,
	"cva": true, "dynamic": true,
}

// calleeName is the last name of the function a call invokes: `memo` for
// `memo(f)` and for `React.memo(f)`.
func (r *scriptRefiner) calleeName(call *ts.Node) string {
	fn := r.field(call, "function")
	switch r.typ(fn) {
	case "identifier":
		return r.text(fn)
	case "member_expression":
		return r.text(r.field(fn, "property"))
	}
	return ""
}

// isStyled reports whether a call is a styled component: the callee is
// styled.div or styled(Box), tagged with a template or called with an object.
func (r *scriptRefiner) isStyled(call *ts.Node) bool {
	t := strings.TrimSpace(r.text(r.field(call, "function")))
	if !strings.HasPrefix(t, "styled") {
		return false
	}
	rest := t[len("styled"):]
	return rest == "" || rest[0] == '.' || rest[0] == '(' || rest[0] == '<'
}

// callable reports whether a constant's value is something a call produced
// (`create(x)`, `f(x) as T`, `await f()`) and the file invokes the constant
// by its name, or hands it to other files as its default export: `const got =
// create(); got('/')`. Such a constant is called like a function, so a call to
// it has a definition to reach. A call-valued constant the file never invokes
// stays no definition.
func (r *scriptRefiner) callable(value *ts.Node, name string) bool {
	cast := false
	for value != nil {
		switch r.typ(value) {
		case "as_expression", "satisfies_expression", "non_null_expression", "parenthesized_expression", "await_expression":
			if value.NamedChildCount() == 0 {
				return false
			}
			cast = true
			value = value.NamedChild(0)
			continue
		case "ternary_expression":
			// `const run = dry ? dryRun : exec` holds one of two named
			// functions. A conditional of anything else is a value.
			if r.typ(r.field(value, "consequence")) != "identifier" || r.typ(r.field(value, "alternative")) != "identifier" {
				return false
			}
			if r.called == nil {
				r.collectCalled()
			}
			return r.called[name]
		case "identifier":
			// `got as unknown as (u: string) => string` retypes another
			// callable; a bare `const a = b` is only an alias.
			if !cast {
				return false
			}
			fallthrough
		case "call_expression":
			if fn := r.field(value, "function"); r.typ(fn) == "import" || (r.typ(fn) == "identifier" && r.text(fn) == "require") {
				// `const f = require('./f')` is an import: a call of f reaches
				// what the module exports, not this constant.
				return false
			}
			if r.called == nil {
				r.collectCalled()
			}
			return r.called[name]
		}
		return false
	}
	return false
}

// collectCalled records every name the file invokes as `name(...)`, and the
// name of a top-level `export default name`.
func (r *scriptRefiner) collectCalled() {
	r.called = make(map[string]bool, 16)
	var walk func(n *ts.Node)
	walk = func(n *ts.Node) {
		switch r.typ(n) {
		case "call_expression":
			if fn := r.field(n, "function"); r.typ(fn) == "identifier" {
				r.called[r.text(fn)] = true
			}
		case "export_statement":
			if v := r.field(n, "value"); r.typ(v) == "identifier" {
				r.called[r.text(v)] = true
			}
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(r.root)
}

// ensureTop collects the top-level names once.
func (r *scriptRefiner) ensureTop() {
	if r.top == nil {
		r.collectTop()
	}
}

// refineDeclaration decides what a top-level `const x = value` defines.
func (r *scriptRefiner) refineDeclaration(sn scriptNode, tag ts.Tag, protoOwners map[string]bool) (definitionFix, bool) {
	decl := sn.n
	var declarator *ts.Node
	for i := 0; i < decl.NamedChildCount(); i++ {
		d := decl.NamedChild(i)
		if r.typ(d) != "variable_declarator" {
			continue
		}
		if name := r.field(d, "name"); name != nil && name.StartByte() == tag.NameRange.StartByte {
			declarator = d
			break
		}
	}
	r.ensureTop()
	topLevel := len(sn.path) >= 2 && (r.typ(sn.path[len(sn.path)-2]) == "program" ||
		(len(sn.path) >= 3 && r.typ(sn.path[len(sn.path)-2]) == "export_statement" && r.typ(sn.path[len(sn.path)-3]) == "program"))
	exported := topLevel && (r.typ(sn.path[len(sn.path)-2]) == "export_statement" || r.listed[tag.Name])
	if declarator == nil {
		return r.refineDestructured(decl, tag, exported), true
	}
	value := r.field(declarator, "value")
	name := tag.Name
	// A shared instance the module hands out by name (`const db = knex(cfg);
	// module.exports = db`, `export default prisma`) is exported as much as
	// `export const db` is. What a require returned is another module's.
	if topLevel && !exported && r.handed[name] && r.instanceValue(value, 0) {
		exported = true
	}

	switch r.typ(value) {
	case "arrow_function", "function_expression", "generator_function":
		if protoOwners[name] {
			return definitionFix{kind: "definition.class"}, true
		}
		return definitionFix{kind: "definition.function"}, true
	case "class":
		return definitionFix{kind: "definition.class"}, true
	case "call_expression":
		callee := r.calleeName(value)
		switch {
		case wrapperCallees[callee], r.isStyled(value):
			return definitionFix{kind: "definition.function"}, true
		case callee == "createContext":
			return definitionFix{kind: "definition.constant"}, true
		}
	}
	if !exported && r.callable(value, name) {
		return definitionFix{kind: "definition.constant"}, true
	}
	if !exported {
		// A pattern for call-valued constants matched a plain value.
		return definitionFix{drop: true}, true
	}
	if r.typ(decl) == "variable_declaration" || (decl.ChildCount() > 0 && r.typ(decl.Child(0)) == "let") {
		return definitionFix{kind: "definition.variable"}, true
	}
	return definitionFix{kind: "definition.constant"}, true
}

// # Destructured aliases
//
// A top-level `const { assign } = Object` declares `assign`, and a bare
// `assign(...)` in the file calls what that declaration holds. The name is a
// definition, flagged an alias (model.Symbol.Alias), when:
//
//   - the object it is read from is a name or a member path (`Object`,
//     `globalThis.performance`) whose first name the file neither declares at
//     its top level nor imports: a property of an object the repository holds
//     is better reached through that object, and `require(...)` or any other
//     call is not a plain object;
//   - it is a shorthand (`{ assign }`) or renamed (`{ keys: listKeys }`)
//     property, without a default;
//   - the file calls it as `name(...)`, or exports the declaration: an alias
//     nothing invokes is no more a definition than `const x = 5` is.
//
// A parameter or a local of the same name is a different binding, which the
// parser's walk already records as such (reference.call.indirect).

// refineDestructured decides what one name of a top-level destructuring
// defines.
func (r *scriptRefiner) refineDestructured(decl *ts.Node, tag ts.Tag, exported bool) definitionFix {
	drop := definitionFix{drop: true}
	var value *ts.Node
	for i := 0; i < decl.NamedChildCount(); i++ {
		d := decl.NamedChild(i)
		if r.typ(d) != "variable_declarator" {
			continue
		}
		if name := r.field(d, "name"); r.typ(name) == "object_pattern" &&
			name.StartByte() <= tag.NameRange.StartByte && tag.NameRange.EndByte <= name.EndByte() {
			value = r.field(d, "value")
			break
		}
	}
	root := value
	for i := 0; i < 8 && r.typ(root) == "member_expression"; i++ {
		root = r.field(root, "object")
	}
	first := r.identifier(root)
	kind := "definition.constant"
	if r.typ(decl) == "variable_declaration" || (decl.ChildCount() > 0 && r.typ(decl.Child(0)) == "let") {
		kind = "definition.variable"
	}
	if exported && value != nil {
		// `export const { useGetPostQuery } = apiSlice`, `export const {
		// selectById: selectUserById } = adapter.getSelectors()`: other files
		// import the name, so it is a definition whatever it is read from.
		// It is no alias of a global: it holds what this file built.
		if first == "" || first == "require" || r.top[first] || r.imported[first] {
			return definitionFix{kind: kind}
		}
	}
	if first == "" || first == "require" || r.top[first] || r.imported[first] {
		return drop
	}
	if !exported {
		if r.called == nil {
			r.collectCalled()
		}
		if !r.called[tag.Name] {
			return drop
		}
	}
	return definitionFix{kind: kind, flags: model.SymbolFlagAlias}
}

// refineScriptDefinitions is the refiner of the three script grammars.
func refineScriptDefinitions(root *ts.Node, lang *ts.Language, file string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	r := &scriptRefiner{lang: lang, src: src, file: file, root: root}
	fixes := make(map[uint32]definitionFix, 16)

	type pending struct {
		tag ts.Tag
		sn  scriptNode
	}
	var decls []pending

	// protoOwners are the names that carry `X.prototype.y = ...`: their
	// declarations are classes.
	protoOwners := map[string]bool{}

	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition") {
			continue
		}
		sn, ok := r.find(tag.Range.StartByte, tag.Range.EndByte)
		if !ok {
			continue
		}
		switch r.typ(sn.n) {
		case "assignment_expression":
			r.ensureTop()
			fix := r.refineAssignment(sn, tag)
			if !fix.drop && fix.owner != "" && strings.HasSuffix(strings.TrimSpace(string(src[sn.n.StartByte():tag.NameRange.StartByte])), ".prototype.") {
				protoOwners[fix.owner] = true
			}
			fixes[tag.NameRange.StartByte] = fix
		case "pair":
			fixes[tag.NameRange.StartByte] = r.refinePair(sn)
		case "method_definition":
			// `const svc = { list() {} }`: the same as `list: function () {}`. One
			// in any other object literal stays a definition with no owner.
			if n := len(sn.path); n >= 3 && r.typ(sn.path[n-2]) == "object" && r.typ(sn.path[n-3]) == "variable_declarator" {
				if fix := r.refineConstantPair(sn, sn.path[n-2], sn.path[n-3]); !fix.drop {
					fixes[tag.NameRange.StartByte] = fix
				}
			}
		case "lexical_declaration", "variable_declaration":
			decls = append(decls, pending{tag: tag, sn: sn})
		case "function_declaration", "generator_function_declaration":
			decls = append(decls, pending{tag: tag, sn: sn})
		}
	}
	for _, d := range decls {
		switch r.typ(d.sn.n) {
		case "function_declaration", "generator_function_declaration":
			if protoOwners[d.tag.Name] && r.typ(d.sn.n) == "function_declaration" {
				fixes[d.tag.NameRange.StartByte] = definitionFix{kind: "definition.class"}
			}
		default:
			if fix, ok := r.refineDeclaration(d.sn, d.tag, protoOwners); ok {
				fixes[d.tag.NameRange.StartByte] = fix
			}
		}
	}
	if len(fixes) == 0 {
		return nil
	}
	return fixes
}

// refineAssignment decides what `left = right` defines, or that it defines
// nothing.
func (r *scriptRefiner) refineAssignment(sn scriptNode, tag ts.Tag) definitionFix {
	drop := definitionFix{drop: true}
	left := r.field(sn.n, "left")
	right := r.field(sn.n, "right")
	if r.typ(left) != "member_expression" || right == nil {
		return drop
	}
	value := r.finalValue(right)
	kind := r.kindOfValue(value)
	if kind == "" {
		return drop
	}
	object := r.field(left, "object")
	property := r.text(r.field(left, "property"))
	level := r.statementLevel(sn.path)

	// X.prototype.name = function
	if r.typ(object) == "member_expression" {
		if r.text(r.field(object, "property")) == "prototype" {
			owner := r.identifier(r.field(object, "object"))
			if owner != "" && kind == "definition.function" {
				return definitionFix{kind: "definition.method", owner: owner}
			}
			return drop
		}
		// module.exports.name = ...
		if level && r.text(object) == "module.exports" {
			return definitionFix{kind: kind}
		}
		return drop
	}

	holder := r.identifier(object)
	switch {
	case holder == "":
		return drop
	case holder == "exports" && level:
		return definitionFix{kind: kind}
	case holder == "module" && property == "exports" && level:
		// The module itself. A named function or class is called what it is
		// called; an anonymous one is the file.
		if n := r.field(value, "name"); n != nil {
			return definitionFix{name: r.text(n), kind: kind}
		}
		if stem := stemName(r.file); stem != "" {
			return definitionFix{name: stem, kind: kind}
		}
		return drop
	case holder == "module", holder == "exports", holder == "this":
		return drop
	case level && r.top[holder] && kind == "definition.function":
		return definitionFix{kind: "definition.method", owner: holder}
	}
	return drop
}

// refinePair decides whether a function-valued entry of an object literal
// defines something: the entries of `module.exports = { ... }`, and those of a
// top-level `const x = { ... }`, which are methods of x.
func (r *scriptRefiner) refinePair(sn scriptNode) definitionFix {
	if len(sn.path) < 3 {
		return definitionFix{drop: true}
	}
	if r.typ(r.field(sn.n, "value")) == "call_expression" {
		return r.refineEndpointPair(sn)
	}
	if len(sn.path) >= 4 && r.typ(sn.path[len(sn.path)-3]) == "pair" {
		return r.refineResolverPair(sn)
	}
	object := sn.path[len(sn.path)-2]
	assign := sn.path[len(sn.path)-3]
	if r.typ(object) == "object" && r.typ(assign) == "variable_declarator" {
		return r.refineConstantPair(sn, object, assign)
	}
	if r.typ(object) != "object" || r.typ(assign) != "assignment_expression" {
		return definitionFix{drop: true}
	}
	left := r.field(assign, "left")
	if strings.TrimSpace(r.text(left)) != "module.exports" || r.field(assign, "right") != object {
		return definitionFix{drop: true}
	}
	// The path to the assignment is the pair's path without the pair and the
	// object.
	if !r.statementLevel(sn.path[:len(sn.path)-2]) {
		return definitionFix{drop: true}
	}
	return definitionFix{kind: "definition.function"}
}

// gqlRootTypes are the keys that make an object literal a GraphQL resolver
// map.
var gqlRootTypes = map[string]bool{"Query": true, "Mutation": true, "Subscription": true}

// refineResolverPair decides a function-valued entry of an object that is
// itself the value of an entry: in a GraphQL resolver map,
//
//	{ Query: { launch: (_, { id }) => ... }, Launch: { isBooked: async () => ... } }
//
// each entry is the resolver of a field, a method named after the field and
// owned by the type (Query.launch, Launch.isBooked), wherever the map is
// written. An object is a resolver map when one of its keys is Query,
// Mutation or Subscription; the other capitalized keys beside it are the
// object types it resolves. Any other nested literal (`{ a: { b: () => 1 } }`)
// defines nothing.
func (r *scriptRefiner) refineResolverPair(sn scriptNode) definitionFix {
	drop := definitionFix{drop: true}
	n := len(sn.path)
	typePair, outer := sn.path[n-3], sn.path[n-4]
	typeName := r.text(r.field(typePair, "key"))
	if typeName == "" || typeName[0] < 'A' || typeName[0] > 'Z' || r.typ(outer) != "object" {
		return drop
	}
	if gqlRootTypes[typeName] {
		return definitionFix{kind: "definition.method", owner: typeName}
	}
	for _, kid := range outer.Children() {
		if kid != nil && r.typ(kid) == "pair" && gqlRootTypes[r.text(r.field(kid, "key"))] {
			return definitionFix{kind: "definition.method", owner: typeName}
		}
	}
	return drop
}

// rtkEndpointBuilders are the methods of an RTK Query endpoint builder.
var rtkEndpointBuilders = map[string]bool{"query": true, "mutation": true, "infiniteQuery": true}

// refineEndpointPair decides an entry whose value is a call: an RTK Query
// endpoint, `getPost: builder.query({ query: (id) => ... })`, written in the
// object the `endpoints: (builder) => ({ ... })` option returns, is a function
// named after the endpoint, which the generated hooks (useGetPostQuery) run.
// Any other call-valued entry defines nothing.
func (r *scriptRefiner) refineEndpointPair(sn scriptNode) definitionFix {
	drop := definitionFix{drop: true}
	fn := r.field(r.field(sn.n, "value"), "function")
	builder := r.text(r.field(fn, "object"))
	if !rtkEndpointBuilders[r.text(r.field(fn, "property"))] || builder == "" {
		return drop
	}
	// Up from the entry: the object, then (through parentheses or a return)
	// the arrow or function whose parameter is the builder, the value of an
	// `endpoints` entry.
	for i := len(sn.path) - 2; i >= 1; i-- {
		n := sn.path[i]
		switch r.typ(n) {
		case "arrow_function", "function_expression":
			param := r.field(n, "parameter")
			if param == nil {
				param = r.field(n, "parameters")
			}
			holder := sn.path[i-1]
			if r.typ(holder) != "pair" || r.text(r.field(holder, "key")) != "endpoints" {
				return drop
			}
			for _, id := range strings.FieldsFunc(r.text(param), func(c rune) bool { return c == '(' || c == ')' || c == ',' || c == ' ' }) {
				if id == builder {
					return definitionFix{kind: "definition.function"}
				}
			}
			return drop
		case "object", "parenthesized_expression", "return_statement", "statement_block":
		default:
			return drop
		}
	}
	return drop
}

// refineConstantPair decides a function-valued entry of an object literal that
// is the value of a declarator: a method of the declared name when the
// declaration is at the top level of the file (exported or not), and nothing
// otherwise. `const c = { bold: (s) => ... }` makes `c.bold(x)` a call of it,
// as `c.bold = (s) => ...` written as a statement already did; a literal in a
// function body, or one passed as an argument, is a value and not a namespace
// the file defines. Nor is one in a component's script (.vue, .svelte,
// .astro): its top level is the component's setup, run once per instance, and
// its constants are that instance's locals.
func (r *scriptRefiner) refineConstantPair(sn scriptNode, object, declarator *ts.Node) definitionFix {
	if r.field(declarator, "value") != object || componentScript(r.file) {
		return definitionFix{drop: true}
	}
	name := r.field(declarator, "name")
	if r.typ(name) != "identifier" {
		return definitionFix{drop: true}
	}
	n := len(sn.path)
	if n < 5 {
		return definitionFix{drop: true}
	}
	decl := sn.path[n-4]
	if t := r.typ(decl); t != "lexical_declaration" && t != "variable_declaration" {
		return definitionFix{drop: true}
	}
	parent := sn.path[n-5]
	top := r.typ(parent) == "program" ||
		(n >= 6 && r.typ(parent) == "export_statement" && r.typ(sn.path[n-6]) == "program")
	if !top {
		return definitionFix{drop: true}
	}
	return definitionFix{kind: "definition.method", owner: r.text(name)}
}

// componentScript reports a single-file component, whose script is parsed
// with the script grammars.
func componentScript(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".vue", ".svelte", ".astro":
		return true
	}
	return false
}

// scriptRequireImports records the path of every `require('p')` in a file,
// wherever it is called, as an import of that path. The names a top-level
// `require` binds are import_bindings.go's.
const scriptRequireImports = `
(call_expression
  function: (identifier) @_f
  arguments: (arguments . (string) @path .)
  (#eq? @_f "require"))
`

func init() {
	registerScriptLanguage("javascript", jsxReferences)
}
