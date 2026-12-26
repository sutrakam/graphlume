package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// kotlinPlainLambdas are the library functions whose lambda takes its value as
// an argument, or takes none, and so leaves `this` as it is outside.
var kotlinPlainLambdas = map[string]bool{
	"let": true, "also": true, "takeIf": true, "takeUnless": true, "repeat": true, "lazy": true, "use": true,
	"synchronized": true, "runCatching": true, "require": true, "check": true, "requireNotNull": true, "checkNotNull": true,
	"forEach": true, "forEachIndexed": true, "onEach": true, "map": true, "mapNotNull": true, "mapIndexed": true, "mapTo": true,
	"mapValues": true, "mapKeys": true, "flatMap": true, "filter": true, "filterNot": true, "filterIndexed": true,
	"any": true, "all": true, "none": true, "count": true, "find": true, "first": true, "firstOrNull": true, "last": true,
	"lastOrNull": true, "single": true, "singleOrNull": true, "indexOfFirst": true, "indexOfLast": true,
	"fold": true, "reduce": true, "sumOf": true, "maxOf": true, "minOf": true, "maxByOrNull": true, "minByOrNull": true,
	"sortedBy": true, "sortedByDescending": true, "groupBy": true, "associate": true, "associateBy": true, "associateWith": true,
	"partition": true, "zip": true, "joinToString": true, "getOrPut": true, "getOrElse": true, "ifEmpty": true, "ifBlank": true,
	"generateSequence": true, "thread": true, "measureTimeMillis": true, "measureNanoTime": true,
}

// kotlinTypeName matches a type written as one name.
var kotlinTypeName = relazy.New(`^[A-Za-z_]\w*$`)

// kotlinLambdaReceiver says what `this` may be where a bare call is written
// inside a lambda. `with(s) { f() }`, `s.apply { f() }` and `s.run { f() }` run
// the lambda on s, whose members a bare name reaches before anything outside:
// the answer is s's type where the source states it, else model.LambdaReceiver.
// Any other function of the repository or a library may declare its parameter
// with a receiver (`build: Shape.() -> Unit`), which the call does not show:
// that is model.LambdaUnknown. "" is a call in no such lambda.
//
// The innermost lambda with a receiver answers. A function, a class or an
// object expression around the call ends the search.
func (w *shWalker) kotlinLambdaReceiver(name *ts.Node, scope int) string {
	unknown := ""
	for n := name; n != nil; n = n.Parent() {
		switch n.Type(w.lang) {
		case "function_declaration", "anonymous_function", "class_body", "object_literal", "source_file":
			return unknown
		case "lambda_literal":
		default:
			continue
		}
		call := n.Parent()
		for i := 0; call != nil && i < 6 && call.Type(w.lang) != "call_expression"; i++ {
			if t := call.Type(w.lang); t == "statements" || t == "lambda_literal" || t == "property_declaration" {
				call = nil
				break
			}
			call = call.Parent()
		}
		if call == nil || call.Type(w.lang) != "call_expression" {
			// A lambda that is a value: whoever declares its type says.
			unknown = model.LambdaUnknown
			continue
		}
		callee, on := kotlinCallee(call, w.lang, w.src)
		switch {
		case callee == "with" && on == "":
			on = kotlinFirstArgument(call, w.lang, w.src)
		case (callee == "apply" || callee == "run") && on != "":
		case callee == "run" || kotlinPlainLambdas[callee]:
			continue
		default:
			unknown = model.LambdaUnknown
			continue
		}
		sh := w.typedShape(classifyReceiver("kotlin", on, "."), scope, "")
		switch {
		case sh.kind == model.ReceiverSelf:
			continue
		case sh.kind == model.ReceiverType && kotlinTypeName.MatchString(sh.receiver):
			return sh.receiver
		}
		return model.LambdaReceiver
	}
	return unknown
}

// kotlinCallee is the name a call expression calls and the text of what it is
// called on, "" where nothing is.
func kotlinCallee(call *ts.Node, lang *ts.Language, src []byte) (name, on string) {
	head := call.NamedChild(0)
	// `f(x) { ... }` may nest: the lambda's call_expression on the call `f(x)`.
	for i := 0; head != nil && i < 3 && head.Type(lang) == "call_expression"; i++ {
		head = head.NamedChild(0)
	}
	if head == nil {
		return "", ""
	}
	switch head.Type(lang) {
	case "simple_identifier":
		return head.Text(src), ""
	case "navigation_expression":
		left, suffix := head.NamedChild(0), head.NamedChild(head.NamedChildCount()-1)
		if left == nil || suffix == nil || suffix.Type(lang) != "navigation_suffix" {
			return "", ""
		}
		return strings.TrimLeft(suffix.Text(src), "?.:! \t\r\n"), strings.TrimSpace(string(src[left.StartByte():suffix.StartByte()]))
	}
	return "", ""
}

// kotlinFirstArgument is the text of a call's first value argument.
func kotlinFirstArgument(call *ts.Node, lang *ts.Language, src []byte) string {
	var find func(n *ts.Node, depth int) *ts.Node
	find = func(n *ts.Node, depth int) *ts.Node {
		for _, c := range n.Children() {
			if c == nil || !c.IsNamed() {
				continue
			}
			switch c.Type(lang) {
			case "value_argument":
				return c
			case "call_suffix", "value_arguments", "call_expression":
				if depth < 4 {
					if got := find(c, depth+1); got != nil {
						return got
					}
				}
			}
		}
		return nil
	}
	if arg := find(call, 0); arg != nil {
		return strings.TrimSpace(arg.Text(src))
	}
	return ""
}
