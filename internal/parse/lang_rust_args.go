package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// rustArgumentReader reads, for each call of a Rust file, the types its
// arguments have where the source shows them (pkg/model/rustargs.go says how
// they are written and what they are for). Shown is: a literal, `vec![..]` and
// `format!(..)`, a struct literal, `T::new(..)` and `T::from(..)`, a slice of
// or a conversion on one of these, and a local or a constant declared with a
// type or initialised from one of these. Anything else is not known.
type rustArgumentReader struct {
	lang   *ts.Language
	src    []byte
	called map[uint32]string // by the byte the callee's name starts at
	// bodies holds the names each function body binds, read on first use;
	// consts the file's constants and statics.
	bodies map[uint32]map[string][]rustBinding
	consts map[string][]rustBinding
}

// rustBinding is one binding of a local name: the type written for it, or the
// value it starts from. Both are nil for a name bound by a pattern.
type rustBinding struct {
	typ, value *ts.Node
}

// rustArgDepth bounds how far one argument is followed through locals and
// conversions.
const rustArgDepth = 6

// callVisitor returns the reader extractCounts calls for each call.
func (r *rustArgumentReader) callVisitor() func(name, list *ts.Node) {
	return func(name, list *ts.Node) {
		var keys []string
		for _, a := range list.Children() {
			if a == nil || a.IsExtra() || !a.IsNamed() || a.Type(r.lang) == "attribute_item" {
				continue
			}
			keys = append(keys, r.typeOf(a, 0))
		}
		if text := model.RustCallArguments(keys); text != "" {
			r.called[name.StartByte()] = text
		}
	}
}

// newRustArgumentReader is nil for another language.
func newRustArgumentReader(language string, lang *ts.Language, src []byte) *rustArgumentReader {
	if language != "rust" {
		return nil
	}
	return &rustArgumentReader{lang: lang, src: src, called: map[uint32]string{}, bodies: map[uint32]map[string][]rustBinding{}}
}

// typeOf is the key of the type an expression has, or "".
func (r *rustArgumentReader) typeOf(n *ts.Node, depth int) string {
	if n == nil || depth > rustArgDepth {
		return ""
	}
	switch n.Type(r.lang) {
	case "string_literal", "raw_string_literal":
		text := n.Text(r.src)
		switch {
		case strings.HasPrefix(text, "b"):
			return "&[u8;]"
		case strings.HasPrefix(text, "c"):
			return "&CStr"
		}
		return "&str"
	case "char_literal":
		if strings.HasPrefix(n.Text(r.src), "b") {
			return "u8"
		}
		return "char"
	case "boolean_literal":
		return "bool"
	case "integer_literal", "float_literal":
		return rustNumberSuffix(n.Text(r.src))
	case "parenthesized_expression":
		return r.typeOf(r.only(n), depth+1)
	case "type_cast_expression":
		if t := n.ChildByFieldName("type", r.lang); t != nil {
			return model.RustTypeKey(t.Text(r.src))
		}
	case "reference_expression":
		inner := r.typeOf(n.ChildByFieldName("value", r.lang), depth+1)
		if inner == "" {
			return ""
		}
		for _, c := range n.Children() {
			if c != nil && c.Type(r.lang) == "mutable_specifier" {
				return "&mut " + inner
			}
		}
		return "&" + inner
	case "index_expression":
		return r.sliced(n, depth)
	case "struct_expression":
		if t := n.ChildByFieldName("name", r.lang); t != nil {
			return model.RustTypeKey(t.Text(r.src))
		}
	case "macro_invocation":
		if m := n.ChildByFieldName("macro", r.lang); m != nil {
			switch strings.TrimPrefix(m.Text(r.src), "std::") {
			case "vec":
				return "Vec"
			case "format":
				return "String"
			}
		}
	case "call_expression":
		return r.returned(n, depth)
	case "identifier":
		return r.named(n, depth)
	}
	return ""
}

func (r *rustArgumentReader) only(n *ts.Node) *ts.Node {
	var one *ts.Node
	for _, c := range n.Children() {
		if c == nil || c.IsExtra() || !c.IsNamed() {
			continue
		}
		if one != nil {
			return nil
		}
		one = c
	}
	return one
}

// sliced is the type of `x[a..b]`: str of a string, [T] of an array or slice.
func (r *rustArgumentReader) sliced(n *ts.Node, depth int) string {
	var parts []*ts.Node
	for _, c := range n.Children() {
		if c != nil && c.IsNamed() && !c.IsExtra() {
			parts = append(parts, c)
		}
	}
	if len(parts) != 2 || parts[1].Type(r.lang) != "range_expression" {
		return ""
	}
	return rustUnsized(r.typeOf(parts[0], depth+1))
}

// rustUnsized is the slice type a value of the type key is sliced to, or "".
func rustUnsized(key string) string {
	key = strings.TrimLeft(strings.TrimPrefix(key, "&mut "), "&")
	switch {
	case key == "str" || key == "String":
		return "str"
	case strings.HasPrefix(key, "[") && strings.HasSuffix(key, ";]"):
		return strings.TrimSuffix(key, ";]") + "]"
	case strings.HasPrefix(key, "["):
		return key
	}
	return ""
}

// returned is the type of a call's result: what a constructor of a type is by
// convention, and what the conversions of the standard library's own types
// give. A method of a value of another type is not known.
func (r *rustArgumentReader) returned(n *ts.Node, depth int) string {
	fn := n.ChildByFieldName("function", r.lang)
	if fn == nil {
		return ""
	}
	if fn.Type(r.lang) == "scoped_identifier" {
		path, name := fn.ChildByFieldName("path", r.lang), fn.ChildByFieldName("name", r.lang)
		if path == nil || name == nil {
			return ""
		}
		typ := model.RustTypeKey(path.Text(r.src))
		if typ == "" || !isCapitalised(typ) || typ == "Default" || typ == "From" {
			return ""
		}
		switch name.Text(r.src) {
		case "new", "from", "default":
			return typ
		case "with_capacity":
			if typ == "Vec" || typ == "String" {
				return typ
			}
		}
		return ""
	}
	if fn.Type(r.lang) != "field_expression" {
		return ""
	}
	field := fn.ChildByFieldName("field", r.lang)
	if field == nil {
		return ""
	}
	on := r.typeOf(fn.ChildByFieldName("value", r.lang), depth+1)
	if on == "" {
		return ""
	}
	slice := rustUnsized(on)
	switch field.Text(r.src) {
	case "clone":
		if on == "&str" || strings.HasPrefix(on, "&[") {
			return on
		}
		return strings.TrimPrefix(strings.TrimPrefix(on, "&mut "), "&")
	case "to_string":
		if slice == "str" {
			return "String"
		}
	case "to_owned":
		switch {
		case on == "&str":
			return "String"
		case strings.HasPrefix(on, "&[") && !strings.HasSuffix(on, ";]"):
			return "Vec"
		}
	case "to_vec":
		if strings.HasPrefix(slice, "[") || rustPlain(on) == "Vec" {
			return "Vec"
		}
	case "as_slice":
		if strings.HasPrefix(slice, "[") {
			return "&" + slice
		}
	case "as_str":
		if rustPlain(on) == "String" {
			return "&str"
		}
	case "as_bytes":
		if slice == "str" {
			return "&[u8]"
		}
	case "into_bytes":
		if on == "String" {
			return "Vec"
		}
	case "into_boxed_slice":
		if on == "Vec" {
			return "Box"
		}
	case "into_boxed_str":
		if on == "String" {
			return "Box"
		}
	}
	return ""
}

func rustPlain(key string) string {
	return strings.TrimLeft(strings.TrimPrefix(key, "&mut "), "&")
}

// named is the type of a local of the enclosing function, or of a constant of
// the file. A name bound more than once has a type only where every binding
// has the same.
func (r *rustArgumentReader) named(n *ts.Node, depth int) string {
	name := n.Text(r.src)
	var found []rustBinding
	root := n
	for p := n.Parent(); p != nil; p = p.Parent() {
		root = p
		if found == nil && p.Type(r.lang) == "function_item" {
			found = r.bodyOf(p)[name]
			if found == nil {
				found = []rustBinding{}
			}
		}
	}
	if len(found) == 0 {
		if r.consts == nil {
			r.consts = map[string][]rustBinding{}
			r.collect(root, r.consts, true, 0)
		}
		found = r.consts[name]
	}
	key := ""
	for i, b := range found {
		k := ""
		switch {
		case b.typ != nil:
			k = model.RustTypeKey(b.typ.Text(r.src))
		case b.value != nil && n.StartByte() >= b.value.EndByte():
			k = r.typeOf(b.value, depth+1)
		}
		if k == "" || i > 0 && k != key {
			return ""
		}
		key = k
	}
	return key
}

func (r *rustArgumentReader) bodyOf(fn *ts.Node) map[string][]rustBinding {
	if names, ok := r.bodies[fn.StartByte()]; ok {
		return names
	}
	names := map[string][]rustBinding{}
	r.bodies[fn.StartByte()] = names
	for _, c := range fn.Children() {
		r.collect(c, names, false, 0)
	}
	return names
}

// collect notes every name bound under n. A function written inside is not
// entered: its names are its own. consts takes the constants of a file and
// its modules only.
func (r *rustArgumentReader) collect(n *ts.Node, names map[string][]rustBinding, consts bool, depth int) {
	if n == nil || depth > shapeMaxDepth {
		return
	}
	typ := n.ChildByFieldName("type", r.lang)
	value := n.ChildByFieldName("value", r.lang)
	switch kind := n.Type(r.lang); kind {
	case "function_item":
		return
	case "const_item", "static_item":
		if name := n.ChildByFieldName("name", r.lang); name != nil {
			names[name.Text(r.src)] = append(names[name.Text(r.src)], rustBinding{typ: typ})
		}
		return
	case "impl_item", "trait_item":
		return
	case "let_declaration", "parameter":
		if consts {
			return
		}
		pattern := n.ChildByFieldName("pattern", r.lang)
		if pattern != nil && pattern.Type(r.lang) == "identifier" {
			names[pattern.Text(r.src)] = append(names[pattern.Text(r.src)], rustBinding{typ: typ, value: value})
			if value != nil {
				r.collect(value, names, consts, depth+1)
			}
			r.collect(n.ChildByFieldName("alternative", r.lang), names, consts, depth+1)
			return
		}
		r.collectPattern(pattern, names, 0)
	case "closure_parameters":
		for _, c := range n.Children() {
			if c != nil && c.Type(r.lang) != "parameter" {
				r.collectPattern(c, names, 0)
			}
		}
	default:
		if !consts {
			r.collectPattern(n.ChildByFieldName("pattern", r.lang), names, 0)
		}
	}
	for _, c := range n.Children() {
		r.collect(c, names, consts, depth+1)
	}
}

// collectPattern notes each identifier of a pattern as bound to something not
// known.
func (r *rustArgumentReader) collectPattern(n *ts.Node, names map[string][]rustBinding, depth int) {
	if n == nil || depth > shapeMaxDepth {
		return
	}
	if t := n.Type(r.lang); t == "identifier" || t == "shorthand_field_identifier" {
		names[n.Text(r.src)] = append(names[n.Text(r.src)], rustBinding{})
	}
	for _, c := range n.Children() {
		r.collectPattern(c, names, depth+1)
	}
}

// rustNumberSuffix is the type a numeric literal states (`5u8`), or "".
func rustNumberSuffix(text string) string {
	hex := strings.HasPrefix(text, "0x")
	for _, s := range []string{"usize", "isize", "u128", "i128", "u16", "u32", "u64", "i16", "i32", "i64", "u8", "i8", "f32", "f64"} {
		if strings.HasSuffix(text, s) && (!hex || s[0] != 'f') {
			return s
		}
	}
	return ""
}
