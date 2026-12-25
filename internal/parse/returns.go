package parse

import (
	"sort"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Return types: what a function or method declares it returns, read so that a
// variable assigned from a call to it has a type. See migration
// migration 0001 and internal/resolve/infer/returned.go.
//
// WHICH LANGUAGES. Only those in which a declared return type binds the value:
// the compiler (Java, C#, TypeScript, Swift, Rust) or the runtime (PHP's
// `: Order` throws a TypeError on anything else) refuses a function that
// returns something other than what it declares. Each also has a local
// declaration the shape walk reads with its initialiser (see producerOf), which
// is the other half: a return type nothing can be assigned from is unused.
//
// Go is read too. With the compiler's type checker (internal/resolve/gotypes)
// its calls are exact already; without it (no Go toolchain on the machine, a
// vendored tree, a checkout that does not build) the declared result is the
// only thing that says what `c := dcnl()` holds. A Go function that returns
// several values is read as its FIRST result, and only the first name of
// `resp, err := f()` is linked to it (see declare).
//
// WHAT IS READ. The plain type name, through normalizeType: the same reading a
// stated parameter or local type gets, so `?Order`, `Order?` and `&Order` are
// Order, and `Box<Order>` is Order. A generic type is read as its outer type,
// as a stated `List<Order>` is: `Optional<Order>`, `Promise<Order>` and
// `Result<Order, E>` are Optional, Promise and Result, which this repository
// rarely defines, and which the resolver then finds no type for. No other
// wrapper is unwrapped: `await` of a Promise or `?` on a Result would need the
// type argument, and the type argument is not what a call on the wrapper
// reaches. `Self`, `this` and a type parameter the definition declares name no
// type of their own and are dropped.

// returnTypeNodes are, per language, the node types that define a function or
// method, and the field that holds what it returns.
var returnTypeNodes = map[string]map[string]string{
	"go":         {"function_declaration": "result", "method_declaration": "result"},
	"java":       {"method_declaration": "type"},
	"c_sharp":    {"method_declaration": "returns", "local_function_statement": "type", "property_declaration": "type"},
	"typescript": tsReturnNodes,
	"tsx":        tsReturnNodes,
	"rust":       {"function_item": "return_type", "function_signature_item": "return_type"},
	"php":        {"method_declaration": "return_type", "function_definition": "return_type"},
	// Python's annotation is optional and unchecked at runtime: a stated return type
	// is read as a declaration, never as proof of what the function returns.
	"python": {"function_definition": "return_type"},
	"scala":  {"function_definition": "return_type"},
	// Kotlin's return type is an unlabelled child, read by position as Swift's is.
	"kotlin": {"function_declaration": ""},
	// Dart's return type is the type_identifier before the name, unlabelled.
	"dart": {"function_signature": "", "method_signature": ""},
	// Swift's grammar labels the return type `name`, as it labels a parameter's
	// type; swiftReturnType reads it by position instead.
	"swift": {"function_declaration": "", "protocol_function_declaration": ""},
	// Objective-C's return type is the parenthesised method_type before the
	// selector, and a property's (or an instance variable's) type leads its
	// struct_declaration; objcDeclaredType reads both. The compiler checks a
	// message to a value of a stated class against that class.
	"objc": {"method_definition": "", "method_declaration": "", "struct_declaration": ""},
}

var tsReturnNodes = map[string]string{
	"function_declaration": "return_type", "method_definition": "return_type",
	"method_signature": "return_type", "abstract_method_signature": "return_type",
	"function_signature": "return_type",
}

// returnsTypes reports whether the language's return types are read.
func returnsTypes(language string) bool { return returnTypeNodes[language] != nil }

// definitionReturnTypes returns, keyed by the start byte of a definition's name,
// the plain type each function or method in the tree declares it returns.
func (p *genericParser) definitionReturnTypes(tree *ts.Tree, src []byte, tags []ts.Tag) (out map[uint32]string) {
	nodes := returnTypeNodes[p.entry.Name]
	if nodes == nil || tree == nil {
		return nil
	}
	defer func() {
		// An untrusted tree, contained as every other reading of it is.
		if recover() != nil {
			RecoveredPanics.Add(1)
			out = nil
		}
	}()
	root := tree.RootNode()
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if aliasNodes[p.entry.Name] != "" && strings.HasPrefix(tag.Kind, "definition") {
			if typ := aliasTarget(p.entry.Name, byRange, tag, p.lang, src); typ != "" {
				if out == nil {
					out = make(map[uint32]string, 16)
				}
				out[tag.NameRange.StartByte] = typ
				continue
			}
		}
		if !strings.HasPrefix(tag.Kind, "definition.method") && !strings.HasPrefix(tag.Kind, "definition.function") &&
			((p.entry.Name != "c_sharp" && p.entry.Name != "objc") || tag.Kind != "definition.field") {
			// A C# property is a field (lang_c_sharp.go) that states its type
			// as a method states what it returns: `Parser.Default.Parse()` is
			// a call on what `Default` declares it is.
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		def := name
		for i := 0; def != nil && i < 3; i++ {
			if _, ok := nodes[def.Type(p.lang)]; ok {
				break
			}
			def = def.Parent()
		}
		if def == nil {
			continue
		}
		field, ok := nodes[def.Type(p.lang)]
		if !ok {
			continue
		}
		var typeNode *ts.Node
		switch p.entry.Name {
		case "kotlin":
			typeNode = kotlinReturnType(def, p.lang)
		case "dart":
			typeNode = dartReturnType(def, p.lang)
		case "swift":
			typeNode = swiftReturnType(def, p.lang)
		case "objc":
			typeNode = objcDeclaredType(def, p.lang)
		case "go":
			typeNode = goFirstResult(def.ChildByFieldName(field, p.lang), p.lang)
		default:
			typeNode = def.ChildByFieldName(field, p.lang)
		}
		if typeNode == nil {
			continue
		}
		plain := plainReturnType
		if p.entry.Name == "go" {
			plain = plainGoReturnType
		}
		typ := plain(typeNode.Text(src), typeParameters(def, p.lang, src))
		if typ == "" && p.entry.Name == "rust" && normalizeType(typeNode.Text(src)) == "Self" {
			typ = rustImplType(def, p.lang, src)
		}
		if typ != "" {
			if out == nil {
				out = make(map[uint32]string, 16)
			}
			out[tag.NameRange.StartByte] = typ
		}
	}
	return out
}

// goFirstResult is the type of the first value a Go function returns: the
// result itself when it is one type, the first entry of a parenthesised list.
func goFirstResult(result *ts.Node, lang *ts.Language) *ts.Node {
	if result == nil {
		return nil
	}
	if result.Type(lang) != "parameter_list" {
		return result
	}
	// The list's first named entry; its type field is the first result.
	if result.NamedChildCount() == 0 {
		return nil
	}
	first := result.NamedChild(0)
	if first == nil {
		return nil
	}
	return first.ChildByFieldName("type", lang)
}

// goPredeclared are the names Go declares itself: none is a type of the
// repository, and a repository type of the same name is shadowed in no file
// that uses these without writing one.
var goPredeclared = map[string]bool{
	"bool": true, "byte": true, "complex64": true, "complex128": true, "error": true,
	"float32": true, "float64": true, "int": true, "int8": true, "int16": true,
	"int32": true, "int64": true, "rune": true, "string": true, "uint": true,
	"uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true,
	"any": true, "comparable": true,
}

// plainGoReturnType reduces a Go result type to the one type a call on its
// value reaches. Unlike plainReturnType it accepts a lowercase name, since an
// unexported type is a type; and it refuses a package-qualified one
// (`*http.Response`), whose last word names a type of ANOTHER package that a
// type of the repository may share a name with.
func plainGoReturnType(text, typeParams string) string {
	t := normalizeType(text)
	if t == "" || strings.ContainsAny(t, ".:\\ {}()") || goPredeclared[t] {
		return ""
	}
	if len(t) == 1 || containsWord(typeParams, t) {
		return ""
	}
	return t
}

// dartReturnType is the type a Dart function or method declares before its name:
// the direct type_identifier of the function_signature, which a method wraps in a
// method_signature. A function with no declared type (`foo() => 1`) or a `void`
// one has none.
func dartReturnType(def *ts.Node, lang *ts.Language) *ts.Node {
	sig := def
	if def.Type(lang) == "method_signature" {
		sig = nil
		for _, kid := range def.Children() {
			if c := kid; c != nil && c.Type(lang) == "function_signature" {
				sig = c
				break
			}
		}
		if sig == nil {
			return nil
		}
	}
	for _, c := range sig.Children() {
		if c == nil || !c.IsNamed() {
			continue
		}
		switch c.Type(lang) {
		case "type_identifier":
			return c
		case "identifier": // the name: no type came before it
			return nil
		}
	}
	return nil
}

// aliasNodes are, per language, the node that declares another name for a type.
var aliasNodes = map[string]string{
	"kotlin": "type_alias", "go": "type_alias", "typescript": "type_alias_declaration", "tsx": "type_alias_declaration",
	"rust": "type_item", "swift": "typealias_declaration", "scala": "type_definition",
}

// aliasTargetNodes are the nodes that name one type, with or without type
// arguments. A union, a function type, an object type or a tuple is no type an
// alias can stand for here.
var aliasTargetNodes = map[string]bool{
	"user_type": true, "type_identifier": true, "generic_type": true,
	"qualified_type": true, "nested_type_identifier": true, "scoped_type_identifier": true, "stable_type_identifier": true,
}

// aliasTarget is the type a type alias stands for, stored as the alias's
// return type: `typealias RawOption = NullableOption<String, String>` is
// NullableOption, and `type Store = db.Repo` is db.Repo. A value of the alias
// is a value of that type, so a call on it reaches what the type declares
// (internal/resolve/infer/aliastype.go, kotlinext.go). An alias of a function
// type (`typealias Echo = (String) -> Unit`) names no type and is "". So is
// Go's `type T Repo`, which is a new type with none of Repo's methods.
func aliasTarget(language string, byRange *descIndex, tag ts.Tag, lang *ts.Language, src []byte) string {
	name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
	if name == nil {
		return ""
	}
	def := name.Parent()
	if def == nil || def.Type(lang) != aliasNodes[language] {
		return ""
	}
	for _, c := range def.Children() {
		if c == nil || !c.IsNamed() || c.StartByte() <= name.StartByte() || !aliasTargetNodes[c.Type(lang)] {
			continue
		}
		if language == "go" {
			t := normalizeType(c.Text(src))
			if t == "" || goPredeclared[t] || containsWord(typeParameters(def, lang, src), t) {
				return ""
			}
			return t
		}
		return plainReturnType(c.Text(src), typeParameters(def, lang, src))
	}
	return ""
}

// kotlinReturnType is the type a Kotlin function declares after its parameter
// list: the direct user_type child before the body. A parameter's type lives
// inside its own node, so the first direct type child is the return type.
func kotlinReturnType(def *ts.Node, lang *ts.Language) *ts.Node {
	var found *ts.Node
	for _, c := range def.Children() {
		if c == nil || !c.IsNamed() {
			continue
		}
		switch c.Type(lang) {
		case "function_body":
			return found
		case "user_type":
			found = c
		}
	}
	return found
}

// swiftReturnType is the type a Swift function declares after `->`: the direct
// child that is a type and follows the parameters. A parameter's own type is
// inside its `parameter` node, never a direct child of the declaration.
func swiftReturnType(def *ts.Node, lang *ts.Language) *ts.Node {
	var found *ts.Node
	for _, c := range def.Children() {
		if c == nil || !c.IsNamed() {
			continue
		}
		typ := c.Type(lang)
		if strings.HasSuffix(typ, "_type") && typ != "type_parameters" && typ != "type_constraints" {
			found = c
		}
		if typ == "function_body" {
			break
		}
	}
	return found
}

// typeParameters is the text of the type parameters a definition declares, ""
// when it declares none.
func typeParameters(def *ts.Node, lang *ts.Language, src []byte) string {
	if tp := def.ChildByFieldName("type_parameters", lang); tp != nil {
		return tp.Text(src)
	}
	for _, kid := range def.Children() {
		if c := kid; c != nil && c.IsNamed() && c.Type(lang) == "type_parameters" {
			return c.Text(src)
		}
	}
	return ""
}

// plainReturnType reduces a declared return type to the one type a call on its
// value reaches, or "" when it names none this resolver should act on.
func plainReturnType(text, typeParams string) string {
	t := normalizeType(text)
	if t == "" {
		return ""
	}
	last := t
	if i := strings.LastIndexAny(t, ".:\\"); i >= 0 {
		last = t[i+1:]
	}
	switch {
	case last == "" || last == "Self" || last == "this" || last == "This":
		// The enclosing type, by a word that names none.
		return ""
	case !isCapitalised(last):
		// A primitive or a keyword (`int`, `string`, `void`, `bool`): no
		// repository type. Every language read here capitalises its classes.
		return ""
	case len(last) == 1 || containsWord(typeParams, last):
		// `<T> T get()`: a type parameter, which names no type of its own.
		return ""
	}
	return t
}

// containsWord reports whether text contains word delimited by non-identifier
// bytes.
func containsWord(text, word string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], word)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(word)
		before := start == 0 || !isIdentByte(text[start-1])
		after := end == len(text) || !isIdentByte(text[end])
		if before && after {
			return true
		}
		i = start + 1
	}
}

// producerWrappers are expressions whose value is, for a call on it, the value
// of the one expression they wrap: `await f()` and `try f()` evaluate to what
// f returns (an `await` of a Promise is not: the declared type is then
// Promise, which the resolver reads as the outer type and finds no member of
// here), and `f()!` and `(f())` are f() itself.
var producerWrappers = map[string]bool{
	"await_expression": true, "try_expression": true, "parenthesized_expression": true,
	"non_null_expression": true,
	// Go's right side of `:=` and `=` is a list, of one expression when there
	// is one value to read.
	"expression_list": true,
}

// producerOf returns the start byte of the name of the call a declaration's
// value is, or 0 when the value is not exactly one call whose callee is a
// plain name or a member of a plain receiver.
//
// A chain (`a.b().c()`) is refused: the producing call's own receiver would
// need a return type first, and a link per hop compounds what a single link
// already risks. So is any call whose name the tags query did not report as a
// call, since the resolver finds the producer by that reference's position.
func (w *shWalker) producerOf(value *ts.Node) uint32 {
	if w.callEnds == nil || value == nil {
		return 0
	}
	n := value
	for i := 0; i < 4 && n != nil && producerWrappers[n.Type(w.lang)]; i++ {
		var inner *ts.Node
		for _, kid := range n.Children() {
			if c := kid; c != nil && c.IsNamed() && c.Type(w.lang) != "try_operator" {
				if inner != nil {
					return 0
				}
				inner = c
			}
		}
		n = inner
	}
	if n == nil {
		return 0
	}
	typ := n.Type(w.lang)
	if !strings.Contains(typ, "call") && !strings.Contains(typ, "invocation") {
		return 0
	}
	args := n.ChildByFieldName("arguments", w.lang)
	if args == nil {
		for _, kid := range n.Children() {
			if c := kid; c != nil && c.IsNamed() && (strings.Contains(c.Type(w.lang), "argument") || c.Type(w.lang) == "call_suffix") {
				args = c
				break
			}
		}
	}
	end := uint32(0)
	switch {
	case args != nil && args.StartByte() > n.StartByte():
		end = args.StartByte()
	case args == nil && producerOnlyLanguages[w.language] && n.ChildByFieldName("block", w.lang) == nil:
		// Ruby calls with no parentheses and no arguments: `Time.now`.
		end = n.EndByte()
	default:
		return 0
	}
	callee := w.src[n.StartByte():end]
	if strings.ContainsAny(string(callee), "()") && !chainLanguages[w.language] {
		// A receiver that is itself a call, or a parenthesised expression.
		return 0
	}
	// The last call name that starts before the arguments.
	i := sort.Search(len(w.callStarts), func(i int) bool { return w.callStarts[i] >= end }) - 1
	if i < 0 || w.callStarts[i] < n.StartByte() {
		return 0
	}
	best := w.callStarts[i]
	bestEnd := w.callEnds[best]
	if bestEnd > end {
		return 0
	}
	// The name must be the callee's last word: what follows it is at most a
	// type argument list, never a further member.
	rest := strings.TrimSpace(string(w.src[bestEnd:end]))
	if rest != "" && !strings.HasPrefix(rest, "<") && !strings.HasPrefix(rest, "::<") {
		return 0
	}
	if w.producerKeys == nil {
		w.producerKeys = make(map[uint32]string, 8)
	}
	w.producerKeys[best] = strings.TrimSpace(string(callee))
	return best
}

// # A module's instance: `export const store = new Store()`
//
// A JavaScript or TypeScript module that builds one instance of a class and
// exports it is called through the instance: `import { store } from './store'`
// and then `store.save()`. The constant names no function, so it has no return
// type, but the language has said what it holds: the class it constructs, or
// the type its declaration states (`const store: Store = make()`). That type
// is recorded as the constant's ReturnType, the field the resolver reads to
// type a value, so a call on the imported name binds the class's member.
//
// Only a declarator whose value is `new C(...)` with C a plain or dotted name,
// or whose stated type is a plain type; a `let` or `var` that is reassigned
// elsewhere is read the same way, as its declaration states.
var scriptInstanceLanguages = map[string]bool{"javascript": true, "typescript": true, "tsx": true}

func (p *genericParser) scriptInstanceTypes(tree *ts.Tree, src []byte, tags []ts.Tag, out *map[uint32]string) {
	if !scriptInstanceLanguages[p.entry.Name] || tree == nil {
		return
	}
	defer func() {
		if recover() != nil {
			RecoveredPanics.Add(1)
		}
	}()
	root := tree.RootNode()
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if tag.Kind != "definition.constant" && tag.Kind != "definition.variable" {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if name == nil {
			continue
		}
		decl := name.Parent()
		if decl == nil || decl.Type(p.lang) != "variable_declarator" {
			continue
		}
		typ := ""
		if t := decl.ChildByFieldName("type", p.lang); t != nil {
			typ = plainReturnType(strings.TrimPrefix(strings.TrimSpace(t.Text(src)), ":"), "")
		}
		if v := decl.ChildByFieldName("value", p.lang); typ == "" && v != nil && v.Type(p.lang) == "new_expression" {
			if ctor := v.ChildByFieldName("constructor", p.lang); ctor != nil {
				switch ctor.Type(p.lang) {
				case "identifier", "member_expression":
					typ = plainReturnType(ctor.Text(src), "")
				}
			}
		}
		if typ == "" {
			continue
		}
		if *out == nil {
			*out = make(map[uint32]string, 4)
		}
		(*out)[tag.NameRange.StartByte] = typ
	}
}

// rustImplType is the type an `impl` block is for, as seen from a function in
// it: `-> Self` in `impl ByteClassSet { fn empty() -> Self }` returns a
// ByteClassSet, and in `impl Default for Config` a Config. "" outside an impl
// (a trait's own `-> Self` names no type) and for a type that is not a plain
// name.
func rustImplType(def *ts.Node, lang *ts.Language, src []byte) string {
	for n, depth := def.Parent(), 0; n != nil && depth < 8; n, depth = n.Parent(), depth+1 {
		switch n.Type(lang) {
		case "impl_item":
			t := n.ChildByFieldName("type", lang)
			if t == nil {
				return ""
			}
			return plainReturnType(t.Text(src), typeParameters(n, lang, src))
		case "trait_item", "source_file":
			return ""
		}
	}
	return ""
}

// objcDeclaredType is the class an Objective-C method declares it returns,
// `- (nullable Cache *)make`, or a property or instance variable declares it
// holds, `@property Cache<P> *cache`: the type name, without its qualifiers,
// pointer or protocol list. `id`, `instancetype` and a C type name no class.
func objcDeclaredType(def *ts.Node, lang *ts.Language) *ts.Node {
	typeOf := func(n *ts.Node) *ts.Node {
		for _, kid := range n.Children() {
			if kid == nil {
				continue
			}
			switch kid.Type(lang) {
			case "type_identifier":
				return kid
			case "generic_specifier":
				for _, g := range kid.Children() {
					if g != nil && g.Type(lang) == "type_identifier" {
						return g
					}
				}
				return nil
			}
		}
		return nil
	}
	if def.Type(lang) == "struct_declaration" {
		return typeOf(def)
	}
	for _, kid := range def.Children() {
		if kid == nil || kid.Type(lang) != "method_type" {
			continue
		}
		for _, t := range kid.Children() {
			if t != nil && t.Type(lang) == "type_name" {
				if n := typeOf(t); n != nil {
					return n
				}
				return nil
			}
		}
		return nil
	}
	return nil
}
