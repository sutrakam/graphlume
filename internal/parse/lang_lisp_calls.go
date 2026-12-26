package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// # Which lists of a Lisp are calls
//
// Common Lisp and Emacs Lisp write everything as a list, and `(total x)` is a
// call of total, or a variable bound by a `let`, a parameter with a default, a
// clause of a `case`, a slot of a class or quoted data, by where it stands.
// The query takes every list that a symbol opens, and lispCalls says which of
// them are calls. What it cannot place (an argument of a macro of the project)
// counts as one: the name then has to be that of a function of the repository
// for anything to come of it.

// lispBinders are the forms whose first argument binds names: a list of
// `(name value)`, or one such list.
var lispBinders = lispWords(`let let* prog prog* symbol-macrolet lambda dolist dotimes do do* do-symbols
	do-external-symbols do-all-symbols multiple-value-bind destructuring-bind with-slots with-accessors
	handler-bind restart-bind flet labels macrolet compiler-let
	if-let if-let* when-let when-let* and-let* while-let pcase-let pcase-let* pcase-dolist letrec dlet
	seq-let seq-doseq named-let let-alist cl-flet cl-flet* cl-labels cl-macrolet cl-symbol-macrolet
	cl-letf cl-letf* cl-dolist cl-dotimes cl-do cl-do* cl-destructuring-bind cl-multiple-value-bind`)

// lispLocalFunctions are the binders that define functions: `((name (args) body))`.
var lispLocalFunctions = lispWords(`flet labels macrolet cl-flet cl-flet* cl-labels cl-macrolet`)

// lispClauses are the forms whose arguments, from the one given, are clauses
// that open with a key, a type or a test and not with a call.
var lispClauses = map[string]int{
	"cond": 1, "case": 2, "ecase": 2, "ccase": 2, "typecase": 2, "etypecase": 2, "ctypecase": 2,
	"handler-case": 2, "restart-case": 2, "cl-case": 2, "cl-ecase": 2, "cl-typecase": 2, "cl-etypecase": 2,
	"pcase": 2, "pcase-exhaustive": 2, "condition-case": 3, "condition-case-unless-debug": 3,
	"declare": 1, "declaim": 1, "defpackage": 1, "define-package": 1, "deftype": 2, "defgeneric": 2,
	"cl-defgeneric": 2, "define-condition": 2, "defclass": 2, "defstruct": 1, "cl-defstruct": 1,
	"cl-defun": 2, "cl-defmacro": 2, "cl-defsubst": 2, "cl-defmethod": 2, "define-inline": 2,
}

// lispWholeClauses are the forms of lispClauses in which only the clause at
// that place is one: the parameter list of a definition whose body follows.
var lispWholeClauses = lispWords(`cl-defun cl-defmacro cl-defsubst cl-defmethod define-inline deftype`)

// lispSlots are the forms whose arguments hold lists of names with options.
var lispSlots = lispWords(`defclass define-condition defstruct cl-defstruct`)

func lispWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// lispCalls reports whether the list opened by a name calls it.
func lispCalls(name *ts.Node, lang *ts.Language, src []byte) bool {
	if name == nil {
		return false
	}
	list := name.Parent()
	if list != nil && list.Type(lang) == "package_lit" {
		list = list.Parent()
	}
	if list == nil {
		return false
	}
	parent := list.Parent()
	if parent == nil {
		return true
	}
	if lispParameters(list, parent, lang) {
		return false
	}
	head := lispHead(parent, lang, src)
	at := lispPlace(parent, list, lang)
	if grand := parent.Parent(); grand != nil {
		if lispParameters(parent, grand, lang) {
			return false // `(size 1)` among the parameters: a default
		}
		outer, place := lispHead(grand, lang, src), lispPlace(grand, parent, lang)
		if lispBinder(outer, lang) && place == 1 || lispSlots[outer] && place >= 2 || lispWholeClauses[outer] && place == lispClauses[outer] {
			return false
		}
		if at == 1 {
			if great := grand.Parent(); great != nil && lispLocalFunctions[lispHead(great, lang, src)] && lispPlace(great, grand, lang) == 1 {
				return false // the parameters of a local function
			}
		}
	}
	if lispBinder(head, lang) && at == 1 {
		return false
	}
	if from := lispClauses[head]; from > 0 && (at == from || at > from && !lispWholeClauses[head]) {
		return false
	}
	word := string(src[name.StartByte():name.EndByte()])
	for n := list; n != nil; n = n.Parent() {
		switch n.Type(lang) {
		case "quoting_lit", "comment", "dis_expr", "include_reader_macro":
			return false
		case "quote":
			if src[n.StartByte()] != '`' {
				return false
			}
		}
		if lispLocalFunctions[lispHead(n, lang, src)] && lispDefinesLocally(n, lang, src, word) {
			return false
		}
	}
	return true
}

// lispBinder is lispBinders, and Common Lisp's `(with-open-file (s path) ...)`:
// a macro named with- binds in its first argument there. In Emacs Lisp it is
// an expression (`with-current-buffer`).
func lispBinder(head string, lang *ts.Language) bool {
	return lispBinders[head] || strings.HasPrefix(head, "with-") && lang.Name == "commonlisp"
}

// lispParameters reports whether list is the parameter list of a definition the
// grammar has a node for.
func lispParameters(list, parent *ts.Node, lang *ts.Language) bool {
	switch t := parent.Type(lang); {
	case t == "defun_header":
		return true
	case elispDefines(t):
		second := parent.NamedChild(1)
		return second != nil && second.StartByte() == list.StartByte()
	}
	return false
}

// lispHead is the word a form opens with, in lower case and without its
// package, or "" when it opens with something else.
func lispHead(form *ts.Node, lang *ts.Language, src []byte) string {
	if form == nil {
		return ""
	}
	var first *ts.Node
	switch form.Type(lang) {
	case "list", "list_lit":
		first = form.NamedChild(0)
	case "special_form":
		first = form.Child(1)
	}
	if first == nil || first.EndByte()-first.StartByte() > 64 {
		return ""
	}
	switch first.Type(lang) {
	case "list", "list_lit", "defun":
		return ""
	}
	word := strings.ToLower(first.Text(src))
	return word[strings.LastIndexByte(word, ':')+1:]
}

// lispPlace is the place of a child in its form, 0 for the word that opens it
// and at most 3: no form tells a later place from the third.
func lispPlace(form, child *ts.Node, lang *ts.Language) int {
	from := 0
	if form.Type(lang) == "special_form" {
		from = 1 // the word is no named node
	}
	for i := 0; i+from < 3; i++ {
		if n := form.NamedChild(i); n == nil || n.StartByte() >= child.StartByte() {
			return i + from
		}
	}
	return 3
}

// lispDefinesLocally reports whether a flet or labels form defines a name.
func lispDefinesLocally(form *ts.Node, lang *ts.Language, src []byte, name string) bool {
	bindings := form.NamedChild(1)
	if bindings == nil {
		return false
	}
	for _, b := range bindings.Children() {
		if b == nil || b.NamedChildCount() == 0 {
			continue
		}
		if first := b.NamedChild(0); strings.EqualFold(first.Text(src), name) {
			return true
		}
	}
	return false
}
