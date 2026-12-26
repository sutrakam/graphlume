package parse

import (
	"strings"
)

// Common Lisp. What the index holds, see fixtures/langs/commonlisp/expected.tsv.
//
// The inferred query reads `defun` and its relatives (defmacro, defgeneric,
// defmethod), `defvar` and `defparameter`. This adds what the grammar gives as a
// plain list:
//
//   - defclass, define-condition and defstruct are classes (also a defstruct with
//     options, `(defstruct (point (:conc-name p-)) x y)`), deftype a type_alias,
//     defconstant a constant;
//   - defpackage, and uiop:define-package, are modules. The name may be a keyword,
//     an uninterned symbol, a string or a symbol, and is held without its prefix;
//   - `(defun (setf area) (v c) ...)` is the function `(setf area)`.
//
// The reader takes `DEFCLASS` and `cl:defclass` for the same symbol, so both are read.
func init() {
	registerDefinitions("commonlisp", lispForm("defclass|define-condition|defstruct", "(sym_lit) @name", "class")+
		lispForm("defstruct", "(list_lit . (sym_lit) @name)", "class")+
		lispForm("deftype", "(sym_lit) @name", "type_alias")+
		lispForm("defconstant", "(sym_lit) @name", "constant")+
		lispForm("defpackage|define-package", "[(sym_lit) @name (str_lit) @name (kwd_lit (kwd_symbol) @name)]", "module")+`
; Calls: every list a symbol opens; lispCalls says which are not (lang_lisp_calls.go).
(list_lit . (sym_lit) @name) @reference.call
(list_lit . (package_lit symbol: (sym_lit) @name)) @reference.call
(defun (defun_header function_name: (list_lit . (sym_lit) @_setf . (sym_lit) .) @name) (#eq? @_setf "setf")) @definition.function
`, false)
	registerNameFix("commonlisp", func(name string) string {
		return strings.Join(strings.Fields(strings.Trim(name, `"`)), " ")
	})
}

// lispForm is a list whose first symbol is one of the heads, with or without a
// package before it, and whose second element holds the name.
func lispForm(heads, name, kind string) string {
	return `
(list_lit . [(sym_lit) (package_lit)] @_head . ` + name + `
  (#match? @_head "(?i)^([a-z0-9.-]+::?)?(` + heads + `)$")) @definition.` + kind + "\n"
}
