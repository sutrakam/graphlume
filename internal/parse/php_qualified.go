package parse

import (
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"

	ts "github.com/odvcencio/gotreesitter"
)

// phpQualifiedShape reads the receiver of a PHP call on a class written with
// its namespace, and reports false for any other call:
//
//	new Http\Request(..)          the construction; the receiver is the whole
//	new \App\Http\Request(..)     class name as written, its kind scope
//	Http\Utils::modify(..)        a static call; the receiver is the class
//	\App\Http\Query::build(..)
//	\App\Text\slug(..)           a function; the receiver is its namespace as
//	Text\slug(..)                written, its kind path
//
// The name is kept as written, backslashes and all: a relative one is read
// against the file's `use` declarations and its namespace, and a leading
// backslash makes it fully qualified, which only the resolver can tell apart. A
// function of the global namespace (`\strlen()`) is left without a name.
func phpQualifiedShape(pre, kind, name string) (callShape, bool) {
	switch {
	case strings.HasSuffix(pre, `\`) && isConstruction(kind):
		written := pre + name
		if !phpClassName(written) {
			return callShape{}, false
		}
		return callShape{kind: model.ReceiverScope, receiver: written}, true
	case pre == `\`:
		// `\helper()`: a function of the global namespace.
		return callShape{kind: model.ReceiverPath, receiver: pre}, true
	case strings.HasSuffix(pre, `\`) && strings.TrimSuffix(pre, `\`) != "" && phpClassName(pre+name):
		return callShape{kind: model.ReceiverPath, receiver: strings.TrimSuffix(pre, `\`)}, true
	case strings.HasSuffix(pre, "::"):
		recv := strings.TrimSpace(pre[:len(pre)-2])
		if !strings.Contains(recv, `\`) || !phpClassName(recv) {
			return callShape{}, false
		}
		return callShape{kind: model.ReceiverScope, receiver: recv}, true
	}
	return callShape{}, false
}

// isConstruction reports whether a tag kind is a `new` (reference.call.new).
func isConstruction(kind string) bool { return strings.HasSuffix(kind, ".new") }

// phpClassName reports whether text is a PHP class name: identifiers joined by
// backslashes, optionally with one leading backslash.
func phpClassName(text string) bool {
	text = strings.TrimPrefix(text, `\`)
	if text == "" {
		return false
	}
	for _, seg := range strings.Split(text, `\`) {
		if !isIdentifier(seg) || strings.ContainsAny(seg, "$@?!") {
			return false
		}
	}
	return true
}

// phpLeadingClassName returns the class name a PHP `new` is followed by,
// namespace included (`Http\Request` in `Http\Request('GET')`), or "".
func phpLeadingClassName(text string) string {
	i := 0
	for i < len(text) {
		c := text[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '\\' || c >= 0x80 {
			i++
			continue
		}
		break
	}
	name := text[:i]
	if !phpClassName(name) {
		return ""
	}
	return name
}

// quoteLanguages are the languages in which both `'` and `"` open a string (or
// a character), so a bracket between them is text. Elsewhere `'` is a
// lifetime, a quote form or part of a name, and only `"` is read.
var quoteLanguages = map[string]bool{
	"php": true, "java": true, "c_sharp": true, "javascript": true, "typescript": true, "tsx": true,
	"kotlin": true, "dart": true, "python": true, "ruby": true, "groovy": true, "c": true, "cpp": true,
	"scala": true, "swift": true,
}

// balancedEndQuoted is balancedEnd that steps over string literals: the index
// just past the bracket that closes the one at text[at], or -1 when it is never
// closed or a string never ends.
func balancedEndQuoted(language, text string, at int) int {
	if at >= len(text) {
		return -1
	}
	open := text[at]
	var shut byte
	switch open {
	case '(':
		shut = ')'
	case '{':
		shut = '}'
	case '[':
		shut = ']'
	default:
		return -1
	}
	depth := 0
	for i := at; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '"' || (c == '\'' && quoteLanguages[language]) || (c == '`' && (language == "javascript" || language == "typescript" || language == "tsx")):
			j := i + 1
			for j < len(text) && text[j] != c {
				if text[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(text) {
				return -1
			}
			i = j
		case c == open:
			depth++
		case c == shut:
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// phpDocblockVar reads `/** @var Adapter $a */` written as the statement just
// before the assignment `$a = ...` n, PHP's convention for stating what a local
// holds where the value does not say. Only a docblock (`/**`) that names this
// variable and one class, optionally nullable (`?A`, `A|null`), counts; a
// union, an array, a generic or a tag on another variable states nothing.
func (w *shWalker) phpDocblockVar(n *ts.Node, name string) string {
	if n.Type(w.lang) != "assignment_expression" {
		return ""
	}
	stmt := n.Parent()
	if stmt == nil || stmt.Type(w.lang) != "expression_statement" {
		return ""
	}
	parent := stmt.Parent()
	if parent == nil {
		return ""
	}
	var prev *ts.Node
	for i := 0; i < parent.NamedChildCount(); i++ {
		c := parent.NamedChild(i)
		if c == nil {
			continue
		}
		if c.StartByte() == stmt.StartByte() && c.EndByte() == stmt.EndByte() {
			break
		}
		prev = c
	}
	if prev == nil || prev.Type(w.lang) != "comment" {
		return ""
	}
	text := w.text(prev)
	if !strings.HasPrefix(text, "/**") {
		return ""
	}
	i := strings.Index(text, "@var")
	if i < 0 || strings.Count(text, "@var") != 1 {
		return ""
	}
	fields := strings.Fields(strings.TrimSuffix(text[i+len("@var"):], "*/"))
	if len(fields) < 2 || fields[1] != "$"+name {
		return ""
	}
	typ := strings.TrimPrefix(fields[0], "?")
	if a, b, ok := strings.Cut(typ, "|"); ok {
		switch {
		case strings.EqualFold(b, "null"):
			typ = a
		case strings.EqualFold(a, "null"):
			typ = b
		default:
			return ""
		}
	}
	typ = strings.TrimPrefix(typ, `\`)
	if phpLeadingClassName(typ) != typ || phpPseudoTypes[strings.ToLower(typ)] {
		return ""
	}
	if strings.Contains(typ, `\`) {
		return typ
	}
	return normalizeType(typ)
}

// phpPseudoTypes are the type names a docblock may write that name no class.
var phpPseudoTypes = map[string]bool{
	"string": true, "int": true, "integer": true, "float": true, "double": true, "bool": true,
	"boolean": true, "array": true, "mixed": true, "object": true, "callable": true,
	"iterable": true, "self": true, "static": true, "parent": true, "void": true, "null": true,
	"false": true, "true": true, "resource": true, "never": true, "scalar": true,
}
