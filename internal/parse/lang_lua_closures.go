package parse

import (
	"regexp"
	"sort"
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
	tags = luaDropDetachedClosureCalls(root, lang, src, tags)
	tags = luaDropLocalValueCalls(root, lang, src, tags)
	tags = luaDropBaseLibraryCalls(src, tags)
	return luaNestedModuleTables(root, lang, src, tags)
}

// # A module table built inside a function
//
// `return function(busted) local block = {} function block.f() end ... end`
// builds the module's table in the function the file returns. The table is
// the object block.f hangs off exactly as a top-level `local block = {}` is,
// so it is recorded as one when the file declares a function on it with
// `function block.f` or `function block:f`. A nested table no function is
// declared on is an ordinary local and is not recorded.
func luaNestedModuleTables(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	owners := map[string]bool{}
	for _, t := range tags {
		if t.Kind != "definition.function" && t.Kind != "definition.method" {
			continue
		}
		head := string(src[t.Range.StartByte:t.NameRange.StartByte])
		if !strings.HasPrefix(head, "function") {
			continue
		}
		head = strings.TrimSpace(strings.TrimPrefix(head, "function"))
		if i := strings.IndexAny(head, ".:"); i > 0 && i == len(head)-1 {
			owners[head[:i]] = true
		}
	}
	if len(owners) == 0 {
		return tags
	}
	var added []ts.Tag
	var walk func(n *ts.Node, depth int)
	walk = func(n *ts.Node, depth int) {
		if n == nil || depth > maxQueryDepth {
			return
		}
		if n.Type(lang) == "variable_declaration" && n.Parent() != nil && n.Parent().Type(lang) != "chunk" {
			if a := n.NamedChild(0); a != nil && a.Type(lang) == "assignment_statement" && a.NamedChildCount() == 2 {
				vars, vals := a.NamedChild(0), a.NamedChild(1)
				if vars.NamedChildCount() == 1 && vals.NamedChildCount() == 1 {
					name, val := vars.NamedChild(0), vals.NamedChild(0)
					if name.Type(lang) == "identifier" && val.Type(lang) == "table_constructor" {
						nm := string(src[name.StartByte():name.EndByte()])
						if owners[nm] {
							delete(owners, nm)
							added = append(added, ts.Tag{
								Kind: "definition.variable", Name: nm,
								Range:     ts.Range{StartByte: n.StartByte(), EndByte: n.EndByte(), StartPoint: n.StartPoint(), EndPoint: n.EndPoint()},
								NameRange: ts.Range{StartByte: name.StartByte(), EndByte: name.EndByte(), StartPoint: name.StartPoint(), EndPoint: name.EndPoint()},
							})
						}
					}
				}
			}
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), depth+1)
		}
	}
	walk(root, 0)
	if len(added) == 0 {
		return tags
	}
	tags = append(tags, added...)
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Range.StartByte < tags[j].Range.StartByte })
	return tags
}

// # A bare call of a local that holds a value
//
// `local concat = table.concat` and `local iter, err = d:select(q)` bind a
// name to a member of the standard library or to what a call returned. A bare
// `concat(x)` or `iter()` calls that value, not some function named concat or
// iter elsewhere in the repository. When every local binding of a name in the
// file is of that kind, and the file defines no function of that name, its
// bare calls are dropped: what they reach is not a definition the index holds.
// A local bound to a member of a required module (`local f = utils.f`), to
// another name or to a function is left to the resolver.

// luaStdNamespaces are the standard library's tables.
var luaStdNamespaces = map[string]bool{
	"string": true, "table": true, "math": true, "os": true, "io": true,
	"coroutine": true, "debug": true, "utf8": true, "package": true,
}

func luaDropLocalValueCalls(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	text := func(n *ts.Node) string { return string(src[n.StartByte():n.EndByte()]) }
	// value[name]: true while every binding seen holds a value; false once one
	// binding may hold a function the index knows.
	value := map[string]bool{}
	mark := func(name string, isValue bool) {
		if old, ok := value[name]; ok {
			value[name] = old && isValue
			return
		}
		value[name] = isValue
	}
	classify := func(v *ts.Node) bool {
		if v == nil {
			return false
		}
		switch v.Type(lang) {
		case "dot_index_expression":
			base := v.NamedChild(0)
			return base != nil && base.Type(lang) == "identifier" && luaStdNamespaces[text(base)]
		case "function_call":
			callee := v.NamedChild(0)
			if callee != nil && callee.Type(lang) == "identifier" && text(callee) == "require" {
				return false
			}
			return true
		}
		return false
	}
	var walk func(n *ts.Node, depth int)
	walk = func(n *ts.Node, depth int) {
		if n == nil || depth > maxQueryDepth {
			return
		}
		switch n.Type(lang) {
		case "function_declaration":
			if name := n.NamedChild(0); name != nil && name.Type(lang) == "identifier" {
				mark(text(name), false)
			}
		case "assignment_statement":
			var names []*ts.Node
			var values []*ts.Node
			for i := 0; i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				switch c.Type(lang) {
				case "variable_list":
					for j := 0; j < c.NamedChildCount(); j++ {
						names = append(names, c.NamedChild(j))
					}
				case "expression_list":
					for j := 0; j < c.NamedChildCount(); j++ {
						values = append(values, c.NamedChild(j))
					}
				}
			}
			local := n.Parent() != nil && n.Parent().Type(lang) == "variable_declaration"
			for i, nm := range names {
				if nm == nil || nm.Type(lang) != "identifier" {
					continue
				}
				if !local {
					// A global or an upvalue assigned: what else it holds is
					// not known here.
					mark(text(nm), false)
					continue
				}
				var v *ts.Node
				switch {
				case i < len(values):
					v = values[i]
				case len(values) > 0 && values[len(values)-1].Type(lang) == "function_call":
					v = values[len(values)-1]
				}
				mark(text(nm), classify(v))
			}
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), depth+1)
		}
	}
	walk(root, 0)
	out := tags[:0]
	for _, t := range tags {
		if (t.Kind == "definition.function" || t.Kind == "definition.method") && value[t.Name] {
			value[t.Name] = false
		}
	}
	for _, t := range tags {
		if t.Kind == "reference.call" && value[t.Name] && t.Range.StartByte == t.NameRange.StartByte {
			continue
		}
		out = append(out, t)
	}
	return out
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
