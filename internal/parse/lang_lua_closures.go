package parse

import (
	ts "github.com/odvcencio/gotreesitter"
)

// # Calls inside a detached closure
//
// A function expression that is not a definition (lang_lua.go) and is not an
// argument of a call is a closure stored somewhere for later: a field set
// inside a function body (`handler.suiteEnd = function() ... end`), a field of
// a table passed as an argument (`setmetatable(t, { __call = function() end })`)
// or a function returned from the file (`return function(options) ... end`).
// When no definition encloses such a closure, the calls in its body would be
// recorded as calls made by the top level of the file, which never runs them.
// They are dropped: there is no symbol to attribute them to.
//
// A closure passed straight to a call (`describe("x", function() f() end)`) is
// kept as the top level's: the top level makes that call, and a test framework
// runs the body as part of loading the file.

func init() {
	sourceTagAdders["lua"] = luaDropDetachedClosureCalls
}

func luaDropDetachedClosureCalls(root *ts.Node, lang *ts.Language, _ []byte, tags []ts.Tag) []ts.Tag {
	type span struct{ a, b uint32 }
	var defs []span
	for _, t := range tags {
		if t.Kind == "definition.function" || t.Kind == "definition.method" {
			defs = append(defs, span{t.Range.StartByte, t.Range.EndByte})
		}
	}
	// detached holds the byte spans of closures that are neither definitions
	// nor call arguments.
	var detached []span
	var walk func(n *ts.Node, depth int)
	walk = func(n *ts.Node, depth int) {
		if n == nil || depth > maxQueryDepth {
			return
		}
		if n.Type(lang) == "function_definition" {
			if p := n.Parent(); p != nil && p.Type(lang) != "arguments" {
				detached = append(detached, span{n.StartByte(), n.EndByte()})
				return
			}
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), depth+1)
		}
	}
	walk(root, 0)
	if len(detached) == 0 {
		return tags
	}
	inside := func(spans []span, a, b uint32) bool {
		for _, s := range spans {
			if s.a <= a && b <= s.b {
				return true
			}
		}
		return false
	}
	out := tags[:0]
	for _, t := range tags {
		if t.Kind == "reference.call" && inside(detached, t.Range.StartByte, t.Range.EndByte) &&
			!inside(defs, t.Range.StartByte, t.Range.EndByte) {
			continue
		}
		out = append(out, t)
	}
	return out
}
