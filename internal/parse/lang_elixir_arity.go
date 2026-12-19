package parse

import (
	"strconv"

	ts "github.com/odvcencio/gotreesitter"
)

// Elixir functions are named by name and arity: `total/1` and `total/2` are
// two functions, and a call reaches the one whose arity it passes. The count is
// recorded on both sides:
//
//   - a clause head `def f(a, b)` takes two, `def f, do: 1` none; a head with a
//     default (`def f(a, b \\ 1)`) is callable at one or two, and records that
//     range (model.RangeArity);
//   - a call passes what it lists, a keyword list counting as one, and one more
//     when it is the right side of a pipe (`list |> f(1)` is `f(list, 1)`);
//   - a capture `&f/2` and `&Mod.f/2` names the arity it captures.
//
// A capture is a reference to the function, not a call of it: nothing runs
// where it is written. It is recorded with the kind elixirCaptureKind, whose
// edge is a reference (resolve/infer edgeKindFor), and is still resolved like a
// call, by its receiver and its arity. `&f(&1)` is an anonymous function that
// calls f, and stays a call.
func init() {
	paramCountQueries["elixir"] = `
(call (identifier) @_d (arguments . (call (identifier) @name (arguments) @params))
  (#any-of? @_d "def" "defp" "defmacro" "defmacrop" "defguard" "defguardp" "defdelegate"))
(call (identifier) @_d (arguments . (binary_operator left: (call (identifier) @name (arguments) @params)))
  (#any-of? @_d "def" "defp" "defmacro" "defmacrop" "defguard" "defguardp" "defdelegate"))
(call (identifier) @_d (arguments . (identifier) @name @params)
  (#any-of? @_d "def" "defp" "defmacro" "defmacrop" "defguard" "defguardp" "defdelegate"))
`
	argCountQueries["elixir"] = `
(call (identifier) @name (arguments) @args)
(call (dot right: (identifier) @name) (arguments) @args)
(unary_operator (binary_operator (identifier) @name (integer) @args))
(unary_operator (binary_operator (call (dot right: (identifier) @name)) (integer) @args))
`
	arityDialects["elixir"] = arityDialect{custom: elixirArity, customParams: elixirParamRange}
	treeTagAdders["elixir"] = elixirCaptures
}

// elixirCaptureKind is the reference kind of a function capture, `&f/1`. It
// contains "call", so the parser gives it a receiver and an arity as it gives a
// call; its edge is a reference (resolve/infer edgeKindFor reads the suffix).
const elixirCaptureKind = "reference.call.capture"

// elixirBareCaptureKind marks a capture of a bare name, `&f/1`, until the
// reference is made: its name is no call node, so it has no shape, and it is
// recorded as written with no receiver.
const elixirBareCaptureKind = elixirCaptureKind + ".bare"

// elixirArity counts one side of an Elixir function's arity; see init.
func elixirArity(n *ts.Node, lang *ts.Language, src []byte) (int, bool) {
	switch n.Type(lang) {
	case "identifier":
		// `def f, do: 1`: a head with no parentheses takes nothing.
		return 0, true
	case "integer":
		if _, ok := elixirCaptureOf(n.Parent(), lang); !ok {
			return 0, false
		}
		v, err := strconv.Atoi(n.Text(src))
		return v, err == nil && v >= 0
	case "arguments":
	default:
		return 0, false
	}
	total := 0
	for _, kid := range n.Children() {
		if kid == nil || !kid.IsNamed() || kid.IsExtra() {
			continue
		}
		if kid.Type(lang) == "binary_operator" && operatorOf(kid, lang) == `\\` {
			// A parameter with a default: the function takes either count.
			return 0, false
		}
		total++
	}
	if call := n.Parent(); call != nil {
		if pipe := call.Parent(); pipe != nil && pipe.Type(lang) == "binary_operator" && operatorOf(pipe, lang) == "|>" &&
			pipe.NamedChildCount() == 2 && pipe.NamedChild(1) == call {
			total++
		}
	}
	return total, true
}

// elixirParamRange counts a clause head as the fewest and most arguments a
// call passes: a parameter with a default (`b \\ 1`) counts toward the most
// only. Elixir defines one function per arity from such a head, so `f/1` and
// `f/2` are both this definition.
func elixirParamRange(n *ts.Node, lang *ts.Language, src []byte) (min, max int, ok bool) {
	if n.Type(lang) != "arguments" {
		c, ok := elixirArity(n, lang, src)
		return c, c, ok
	}
	for _, kid := range n.Children() {
		if kid == nil || !kid.IsNamed() || kid.IsExtra() {
			continue
		}
		max++
		if !(kid.Type(lang) == "binary_operator" && operatorOf(kid, lang) == `\\`) {
			min++
		}
	}
	return min, max, true
}

// operatorOf is the operator token of a binary or unary operator node.
func operatorOf(n *ts.Node, lang *ts.Language) string {
	for _, kid := range n.Children() {
		if kid != nil && !kid.IsNamed() {
			return kid.Type(lang)
		}
	}
	return ""
}

// elixirCaptureOf reports whether a binary operator is the `f/2` of a capture
// `&f/2`, and returns the node that names the function: an identifier, or the
// call `Mod.f` written without parentheses.
func elixirCaptureOf(bin *ts.Node, lang *ts.Language) (*ts.Node, bool) {
	if bin == nil || bin.Type(lang) != "binary_operator" || operatorOf(bin, lang) != "/" || bin.NamedChildCount() != 2 {
		return nil, false
	}
	un := bin.Parent()
	if un == nil || un.Type(lang) != "unary_operator" || operatorOf(un, lang) != "&" {
		return nil, false
	}
	if r := bin.NamedChild(1); r == nil || r.Type(lang) != "integer" {
		return nil, false
	}
	left := bin.NamedChild(0)
	switch {
	case left == nil:
		return nil, false
	case left.Type(lang) == "identifier":
		return left, true
	case left.Type(lang) == "call" && left.NamedChildCount() == 1 && left.NamedChild(0).Type(lang) == "dot":
		return left, true
	}
	return nil, false
}

// elixirCaptures records each capture `&f/2` and `&Mod.f/2` as a capture: the
// tag the call query made of `Mod.f` gets the capture kind, and a bare `f`,
// which no query tags, gets a tag of its own.
func elixirCaptures(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	byName := map[uint32]int{}
	for i, t := range tags {
		if t.Kind == "reference.call" {
			byName[t.NameRange.StartByte] = i
		}
	}
	stack := []*ts.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if n.Type(lang) == "binary_operator" {
			if fn, ok := elixirCaptureOf(n, lang); ok {
				if fn.Type(lang) == "identifier" {
					tags = append(tags, ts.Tag{Kind: elixirBareCaptureKind, Name: fn.Text(src), NameRange: fn.Range(), Range: n.Parent().Range()})
				} else if dot := fn.NamedChild(0); dot != nil {
					if name := dot.NamedChild(dot.NamedChildCount() - 1); name != nil {
						if i, ok := byName[name.StartByte()]; ok {
							tags[i].Kind = elixirCaptureKind
						}
					}
				}
			}
		}
		for _, kid := range n.Children() {
			if kid != nil && kid.IsNamed() {
				stack = append(stack, kid)
			}
		}
	}
	return tags
}
