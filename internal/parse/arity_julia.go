package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Arity for Julia. A function is a set of methods, and a call reaches the one
// its POSITIONAL arguments select: `nrow(df)` and `nrow(df, col)` are two
// methods. Keyword arguments take no part in dispatch. So both sides count
// positional items only:
//
//	parameters  the items of the method's argument list before `;`. A
//	            positional default (`b=2`) counts toward the most only (Julia
//	            defines one method per count from it), a splat (`xs...`) opens
//	            the tail, and everything after `;` is a keyword parameter and
//	            is not counted.
//	arguments   the items of the call's argument list before `;` that are not
//	            written `k=v` (in a call that is always a keyword argument),
//	            and the closure of a `do` block, which is passed first. A splat
//	            before `;` passes an unknown number, so the count is unknown.
//
// Types are not read: two methods of one count are told apart by the types of
// their arguments, which a call does not state, and stay a choice the resolver
// does not make (resolve/infer pickModular).
func init() {
	var params strings.Builder
	for _, s := range juliaParamShapes() {
		params.WriteString("(function_definition (signature " + s + "))\n")
		params.WriteString("(assignment . " + s + " . (operator))\n")
	}
	paramCountQueries["julia"] = params.String()
	argCountQueries["julia"] = `
((call_expression . (identifier) @name (argument_list) @args)
  (#not-has-ancestor? @args signature))
((call_expression . (field_expression (_) . (identifier) @name .) (argument_list) @args)
  (#not-has-ancestor? @args signature))
((call_expression . (parametrized_type_expression . (identifier) @name) (argument_list) @args)
  (#not-has-ancestor? @args signature))
`
	arityDialects["julia"] = arityDialect{custom: juliaArgCount, customParams: juliaParamRange}
}

// juliaParamShapes are the left sides of a method definition (juliaDefinitions'
// shapes) with the call's argument list captured as @params.
func juliaParamShapes() []string {
	call := `(call_expression . [
    (identifier) @name
    (operator) @name
    (field_expression (_) . (identifier) @name .)
    (field_expression (quote_expression (operator) @name))
    (field_expression (quote_expression (parenthesized_expression (operator) @name)))
    (parametrized_type_expression . (identifier) @name)
  ] . (argument_list) @params)`
	return []string{
		call,
		"(typed_expression " + call + ")",
		"(where_expression " + call + ")",
		"(where_expression (typed_expression " + call + "))",
		"(typed_expression (where_expression " + call + "))",
	}
}

// juliaArgCount counts the positional arguments of a call; see init.
func juliaArgCount(n *ts.Node, lang *ts.Language, _ []byte) (int, bool) {
	if n.Type(lang) != "argument_list" {
		return 0, false
	}
	total := 0
	for _, kid := range n.Children() {
		if kid == nil || kid.IsExtra() {
			continue
		}
		if !kid.IsNamed() {
			if kid.Type(lang) == ";" {
				break
			}
			continue
		}
		switch kid.Type(lang) {
		case "assignment":
			// `k=v` in a call is a keyword argument.
		case "splat_expression":
			return 0, false
		default:
			total++
		}
	}
	if next := n.NextSibling(); next != nil && next.Type(lang) == "do_clause" {
		total++
	}
	return total, true
}

// juliaParamRange counts a method's positional parameters as the fewest and
// most arguments a call passes; see init.
func juliaParamRange(n *ts.Node, lang *ts.Language, _ []byte) (min, max int, ok bool) {
	if n.Type(lang) != "argument_list" {
		return 0, 0, false
	}
	for _, kid := range n.Children() {
		if kid == nil || kid.IsExtra() {
			continue
		}
		if !kid.IsNamed() {
			if kid.Type(lang) == ";" {
				break
			}
			continue
		}
		switch kid.Type(lang) {
		case "assignment":
			max++
		case "splat_expression":
			return min, model.ArityUnbounded, true
		default:
			min++
			max++
		}
	}
	return min, max, true
}
