package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Scheme. What the index holds, see fixtures/langs/scheme/expected.tsv.
//
// The grammar reads any parenthesised form as a list, so a definition is a list
// whose first symbol says so:
//
//   - `(define (f x) ...)`, `(define ((f x) y) ...)` and `(define f (lambda ...))` are
//     functions, any other `(define x ...)` a variable;
//   - define-syntax, define-syntax-rule and define-macro name a function: it is
//     applied like one;
//   - define-values names variables;
//   - define-record-type and define-structure name a class. The constructor, the
//     predicate, and the accessors and modifiers of the fields that SRFI 9 and R7RS
//     write out are functions: they are what other code calls.
//
// Not definitions: a variable defined inside a procedure or a let, a form behind
// `#;` or in a comment, and the accessors R6RS makes up from the field names.
func init() {
	head := func(names ...string) string {
		return `(#any-of? @_head "` + strings.Join(names, `" "`) + `")`
	}
	// A clause of an R6RS record, where SRFI 9 has a constructor or a field.
	const notClause = ` (#not-any-of? @_first "fields" "parent" "parent-rtd" "protocol" "sealed" "opaque" "nongenerative")`
	registerDefinitions("scheme", `
(list . (symbol) @_head . (list . (symbol) @name) `+head("define", "define-syntax-rule", "define-macro", "define-syntax")+`) @definition.function
(list . (symbol) @_head . (list . (list . (symbol) @name)) `+head("define")+`) @definition.function
(list . (symbol) @_head . (symbol) @name `+head("define")+`) @definition.variable
(list . (symbol) @_head . (symbol) @name `+head("define-syntax", "define-macro")+`) @definition.function
(list . (symbol) @_head . (list (symbol) @name @definition.variable) `+head("define-values")+`)

(list . (symbol) @_head . [(symbol) @name (list . (symbol) @name)] `+head("define-record-type", "define-structure")+`) @definition.class
(list . (symbol) @_head . (_) . [(symbol) @name (list . (symbol) @name)] @_first
  `+head("define-record-type")+`
  (#not-match? @_first "^\\((fields|parent|parent-rtd|protocol|sealed|opaque|nongenerative)[ \\t\\r\\n)]")) @definition.function
(list . (symbol) @_head . (_) . (_) . (symbol) @name `+head("define-record-type")+`) @definition.function
(list . (symbol) @_head . (_) . (_) . (_) (list . (symbol) @_first . (symbol) @name @definition.function)
  `+head("define-record-type")+notClause+`)
(list . (symbol) @_head . (_) . (_) . (_) (list . (symbol) @_first . (symbol) . (symbol) @name @definition.function)
  `+head("define-record-type")+notClause+`)
`, true)
	definitionRefiners["scheme"] = schemeLocals
}

// schemeBodies are the forms whose body has definitions of its own.
var schemeBodies = map[string]bool{
	"define": true, "lambda": true, "case-lambda": true, "named-lambda": true, "let": true, "let*": true,
	"letrec": true, "letrec*": true, "let-values": true, "let*-values": true, "fluid-let": true,
	"parameterize": true, "define-syntax": true, "define-syntax-rule": true, "define-macro": true,
}

// schemeLocals drops what a `#;` comments out, and a variable of a procedure or a
// let, and makes a variable that is defined as a lambda a function.
func schemeLocals(root *ts.Node, lang *ts.Language, _ string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	var fixes map[uint32]definitionFix
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if !strings.HasPrefix(tag.Kind, "definition.") {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		variable := tag.Kind == "definition.variable"
		if variable && schemeProcedure(name, lang, src) {
			variable = false
			if fixes == nil {
				fixes = map[uint32]definitionFix{}
			}
			fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.function"}
		}
		drop := false
		for p := name; p != nil && !drop; p = p.Parent() {
			switch p.Type(lang) {
			case "comment":
				drop = true
			case "list":
				first := p.NamedChild(0)
				drop = variable && p.StartByte() < tag.Range.StartByte &&
					first != nil && first.Type(lang) == "symbol" && schemeBodies[first.Text(src)]
			}
		}
		if drop {
			if fixes == nil {
				fixes = map[uint32]definitionFix{}
			}
			fixes[tag.NameRange.StartByte] = definitionFix{drop: true}
		}
	}
	return fixes
}

// schemeProcedure reports whether the value written after a name is a lambda.
func schemeProcedure(name *ts.Node, lang *ts.Language, src []byte) bool {
	if name == nil || name.Parent() == nil {
		return false
	}
	form := name.Parent()
	value := form.NamedChild(2)
	if head := form.NamedChild(0); head == nil || head.Text(src) != "define" || value == nil || value.Type(lang) != "list" {
		return false
	}
	first := value.NamedChild(0)
	if first == nil {
		return false
	}
	text := first.Text(src)
	return text == "lambda" || text == "case-lambda" || text == "named-lambda"
}
