package parse

import (
	"regexp"
	"strings"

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

//
// # A bare call of the base library
//
// `type(x)`, `pairs(t)`: a bare name reaches a global or a local, never a
// field. `function types.type()` defines the field `type` of `types`, and the
// bare `type(x)` in the same file is still the global function. Unless the
// file binds the name itself (`local type = ...`, `function type()`, a
// parameter, a loop variable), a bare call of a base-library name is the
// base library's and is dropped: the repository does not define it.

func init() {
	sourceTagAdders["lua"] = luaRefineCalls
}

// luaBaseLibrary is the global functions of the base library.
var luaBaseLibrary = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`print require pairs ipairs tostring tonumber type assert error pcall xpcall
		select setmetatable getmetatable rawget rawset rawequal rawlen next unpack
		load loadstring loadfile dofile collectgarbage`) {
		luaBaseLibrary[w] = true
	}
}

func luaRefineCalls(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	return luaDropBaseLibraryCalls(src, luaDropDetachedClosureCalls(root, lang, src, tags))
}

// luaBindsName reports whether the file binds name as a plain name anywhere:
// a local, a global function or assignment, a parameter or a loop variable.
// Read loosely, so that a doubtful file keeps its calls.
func luaBindsName(src []byte, name string) bool {
	n := regexp.QuoteMeta(name)
	re := regexp.MustCompile(`(?m)\blocal\b[^\n=]*\b` + n + `\b|\bfunction\s+` + n + `\s*\(|^\s*` + n + `\s*=[^=]|\bfunction\b[^\n(]*\([^)]*\b` + n + `\b|\bfor\b[^\n]*\b` + n + `\b[^\n]*\b(in|=)\b`)
	return re.Match(src)
}

func luaDropBaseLibraryCalls(src []byte, tags []ts.Tag) []ts.Tag {
	bound := map[string]bool{}
	out := tags[:0]
	for _, t := range tags {
		if t.Kind == "reference.call" && luaBaseLibrary[t.Name] && t.Range.StartByte == t.NameRange.StartByte {
			b, seen := bound[t.Name]
			if !seen {
				b = luaBindsName(src, t.Name)
				bound[t.Name] = b
			}
			if !b {
				continue
			}
		}
		out = append(out, t)
	}
	return out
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
