package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

var (
	// A Kotlin file is read as Ktor only when it imports Ktor: a `get("/x")`
	// call is otherwise any function of that name.
	ktorImport = relazy.New(`(?m)^\s*import\s+io\.ktor\.`)
	// `fun Route.users() {` and `fun Route.users() = route("/x") { ... }` hold
	// routes of the router they are called on.
	ktorExtFun = relazy.New(`\bfun\s+(?:Route|Routing)\.(\w+)\s*\(`)
)

// ktorFun is one Route extension function and where its body is.
type ktorFun struct {
	name       string
	start, end int
}

func ktorFuns(v *codeView) []ktorFun {
	var out []ktorFun
	v.build()
	for _, m := range ktorExtFun.FindAllStringSubmatchIndex(v.code, -1) {
		params, ok := v.pair[m[1]-1]
		if !ok {
			continue
		}
		open := strings.IndexByte(v.code[params:], '{')
		if open < 0 {
			continue
		}
		if end, ok := v.pair[params+open]; ok {
			out = append(out, ktorFun{v.code[m[2]:m[3]], params, end})
		}
	}
	return out
}

// ktorScope is what holds a call: the prefix of the route("/p") { } blocks
// around it, the Route extension function it is in, and whether it is in a
// routing scope at all. A verb outside one is an ordinary function call.
func ktorScope(v *codeView, i int, funs []ktorFun, consts *constSet) (prefix, fun string, routing bool) {
	calls := v.calls
	for p := calls[i].Parent; p >= 0; p = calls[p].Parent {
		c := calls[p]
		if c.BlockOpen < 0 || calls[i].NameStart < c.BlockOpen {
			continue // held by the parentheses, not the block
		}
		switch {
		case c.Name == "routing":
			routing = true
		case c.Name == "route" && c.RecvStart == c.NameStart && len(c.Args) > 0:
			prefix = joinRoutePath(consts.path(v.arg(c.Args[0])).val, prefix)
		}
	}
	for _, f := range funs {
		if f.start < calls[i].NameStart && calls[i].NameStart < f.end {
			fun, routing = f.name, true
		}
	}
	return prefix, fun, routing
}

// extractKtor reads `routing { get("/x") { } }` trees, composing the path of
// each nested `route("/p") { }`. A verb call outside a routing scope is an
// ordinary function call and yields nothing.
func extractKtor(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !ktorImport.MatchString(src) {
		return nil
	}
	v := newCodeView(src, scanKotlin)
	calls := v.allCalls()
	consts := readConsts(v)
	funs := ktorFuns(v)
	var out []Route
	for i, c := range calls {
		verb := strings.ToUpper(c.Name)
		if !httpMethods[verb] || c.Name != strings.ToLower(c.Name) || c.RecvStart != c.NameStart || c.BlockOpen < 0 || len(c.Args) > 1 || c.Generic != "" {
			continue
		}
		prefix, _, routing := ktorScope(v, i, funs, consts)
		if !routing {
			continue
		}
		path := readPath{full: true}
		if len(c.Args) == 1 {
			path = consts.path(v.arg(c.Args[0]))
		}
		full := joinRoutePath(prefix, path.val)
		if full == "" {
			full = "/"
		}
		r := Route{Method: verb, Path: full, Framework: FrameworkKtor, Line: v.line(c.NameStart),
			Confidence: model.ConfidenceHigh, Unresolved: unreadNote(readPath{full: true}, path, readPath{full: true})}
		// The trailing lambda is the handler: it has no name, and without its
		// span nothing the lambda calls is attributed to the route.
		r.setInline(v.span(c.BlockOpen, c.BlockClose+1))
		out = append(out, r)
	}
	return out
}
